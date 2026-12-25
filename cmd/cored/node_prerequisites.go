package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/nodeexecute"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type nodePrerequisites struct {
	repo    repository.Repository
	secrets secretResolver
	runs    *workflow.RunLog
	agent   *connectorAgentRuntime
	events  *eventpub.Publisher
}

func (r *nodePrerequisites) EnsureNodePrerequisites(ctx context.Context, run workflow.RunRecord, node workflow.NodeView) error {
	spec, found, err := readNodeExecuteOps(ctx, r.repo, node.PrerequisiteRef)
	if err != nil || !found || spec.Implementation.Type != nodeexecute.ImplBootstrap {
		return fmt.Errorf("节点前置引用需要可读的 bootstrap 声明")
	}
	if err := spec.Validate(); err != nil {
		return err
	}
	recordNodeExecutionSource(r.runs, run, node, spec, "prerequisite-source")
	machine, err := machineRuntimeChannel(ctx, r.repo, r.secrets, spec.Remote.Provider, "")
	if err != nil {
		return err
	}
	bootstrap := *spec.Implementation.Bootstrap
	report, err := nodeexecute.ProbeBootstrap(ctx, bootstrap, machine.RunPOSIX)
	if err != nil {
		return fmt.Errorf("节点前置探测失败: %w", err)
	}
	input, err := json.Marshal(map[string]any{"dependencies": report.Missing})
	if err != nil {
		return fmt.Errorf("节点前置检查结果不可编码")
	}
	art := workflow.NodeArtifact{Node: node.Name, Phase: node.Phase, Kind: schemelib.ArtifactKindNodeResult,
		Name: node.Name + ":prerequisite", Role: "prerequisite", Summary: string(input)}
	if !r.runs.RecordArtifact(run.Run, art) {
		return fmt.Errorf("节点前置检查结果无法归档")
	}
	if len(report.Missing) == 0 {
		return nil
	}
	// A probe-only gap can never be fixed by an initialization session.
	for _, gap := range report.Missing {
		if !gap.CanInitialize {
			return fmt.Errorf("缺少节点依赖 %s，未声明安装动作", gap.Name)
		}
	}
	if r.agent == nil {
		return fmt.Errorf("节点缺依赖，初始化 Agent 未接入")
	}
	// Give the initializer only the dependency report from this node.
	art.Role = "result"
	initRun := workflow.RunRecord{Run: run.Run, NodeArtifacts: []workflow.NodeArtifact{art}}
	operation, err := initializerOperation(ctx, r.repo, bootstrap.Initializer)
	if err != nil {
		return err
	}
	initNode := workflow.NodeView{Name: node.Name, Phase: node.Phase, Unit: schemelib.NodeUnitAgent,
		Provider: workflow.ProviderOpenAICLI, Connector: bootstrap.Initializer.Connector,
		AgentRef: bootstrap.Initializer.AgentRef, Op: operation, ContextFields: []string{"result"},
		Prompt: bootstrap.Initializer.Prompt + "\n只能选择声明中可初始化的依赖。确认执行已声明的初始化动作时，结尾另起一行输出 [decision:initialize]。"}
	session, decision, err := r.agent.invokeContext(ctx, initRun, initNode)
	if err != nil {
		return fmt.Errorf("初始化 Agent 执行失败: %w", err)
	}
	if !r.runs.RecordArtifact(run.Run, workflow.NodeArtifact{Node: node.Name, Phase: node.Phase, Kind: schemelib.ArtifactKindAgentSession,
		Name: session, Role: "initialization", Summary: session}) {
		return fmt.Errorf("初始化 Agent 会话无法归档")
	}
	if r.events != nil {
		_, _ = r.events.PublishAs(eventpub.Request{Type: schemelib.EventTypeNodeInitializationSessionCompleted, Run: run.Run,
			Involved: "Workflow/global/" + run.Workflow, SessionID: session, Decision: decision,
			DedupKey: fmt.Sprintf("node-init:%d:%s:%s", run.Run, node.Name, session)}, eventpub.SourceAgent)
	}
	if decision != "initialize" {
		return fmt.Errorf("初始化 Agent 未选中已声明的初始化动作")
	}
	if !r.waitingOnNode(run.Run, node.Phase) {
		return fmt.Errorf("节点已离开前置检查状态")
	}
	final, err := nodeexecute.InitializeBootstrap(ctx, bootstrap, machine.RunPOSIX)
	if err != nil {
		return err
	}
	if len(final.Missing) != 0 {
		return fmt.Errorf("节点独立复查仍缺 %d 项依赖", len(final.Missing))
	}
	return nil
}

func (r *nodePrerequisites) waitingOnNode(id int64, phase string) bool {
	run, ok := r.runs.RunOf(id)
	return ok && run.Phase == phase && run.Status == workflow.RunSuspended
}

// Use the registered Agent startup binding, not an op supplied in the
// prerequisite prompt. Older Agents can omit runtime if the choice is unique.
func initializerOperation(ctx context.Context, src sessionpolicy.Reader, init nodeexecute.BootstrapAgent) (string, error) {
	var agent agentStartup
	scope, name := serviceAgentKey(init.AgentRef)
	if scope == "" || name == "" {
		return "", fmt.Errorf("无效的初始化 Agent 引用")
	}
	if _, err := sessionpolicy.Read(ctx, src, "Agent/"+scope+"/"+name, &agent); err != nil {
		return "", err
	}
	cli := "ConnectorOps/global/" + init.Connector
	if agent.Startup.CLIRef != "" && agent.Startup.CLIRef != cli {
		return "", fmt.Errorf("初始化 Agent 和连接器不匹配")
	}
	var conn struct {
		Mode string
		Ops  []string
	}
	if _, err := sessionpolicy.Read(ctx, src, cli, &conn); err != nil {
		return "", err
	}
	if conn.Mode != schemelib.ConnectorOpsSpecModeCli && conn.Mode != schemelib.ConnectorOpsSpecModeBoth {
		return "", fmt.Errorf("初始化需要 CLI 连接器")
	}
	var candidates []string
	for _, op := range conn.Ops {
		runtime, ok := strings.CutSuffix(op, "-exec")
		if !ok || !slices.Contains([]string{"codex", "opencode", "cursor", "dsh", "claude", "pi"}, runtime) {
			continue
		}
		if agent.Runtime != "" && agent.Runtime != runtime || agent.Startup.Operation != "" && agent.Startup.Operation != op {
			continue
		}
		candidates = append(candidates, op)
	}
	if len(candidates) != 1 {
		return "", fmt.Errorf("初始化 Agent 缺少唯一匹配的执行操作")
	}
	return candidates[0], nil
}
