package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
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
	if len(node.PrerequisiteVersions) > 0 && node.PrerequisiteVersions[node.PrerequisiteRef] != spec.ResourceVersion {
		return fmt.Errorf("节点前置声明版本变化，请重新启动")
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
	initNode, err := initializerNode(ctx, r.repo, run.WorkScope(), node, bootstrap.Initializer)
	if err != nil {
		return err
	}
	if initNode.AgentWorkRef != "" {
		if len(node.PrerequisiteVersions) == 0 {
			return fmt.Errorf("初始化工作方案未固定，请重新启动")
		}
		expected := maps.Clone(node.PrerequisiteVersions)
		delete(expected, node.PrerequisiteRef)
		if !maps.Equal(expected, initNode.SchemeVersions) {
			return fmt.Errorf("初始化工作方案版本变化，请重新启动")
		}
		// resolveWorker supplies the plan prompt. Carry the declaration's narrower
		// instructions as part of this isolated report, never its shell commands.
		data, err := json.Marshal(map[string]any{"dependencies": report.Missing, "instructions": bootstrap.Initializer.Prompt + initializerDecision})
		if err != nil {
			return err
		}
		art.Summary = string(data)
	}
	initRun := workflow.RunRecord{Run: run.Run, WorkflowScope: run.WorkScope(), NodeArtifacts: []workflow.NodeArtifact{art}}
	if initNode.AgentWorkRef != "" {
		initRun.PlanInputs = run.ReviewedInputs()
	}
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

const initializerDecision = "\n只能选择声明中可初始化的依赖。确认执行已声明的初始化动作时，结尾另起一行输出 [decision:initialize]。"

// Bind separately: a node may itself be an Agent with a different model pool.
func pinInitializer(ctx context.Context, src sessionpolicy.Reader, scope string, n *workflow.NodeView) error {
	if src == nil {
		return fmt.Errorf("初始化声明读取器不可用")
	}
	kind, owner, name, err := sessionpolicy.Split(n.PrerequisiteRef)
	if err != nil || kind != schemelib.KindNodeExecuteOps {
		return fmt.Errorf("无效的初始化声明引用")
	}
	obj, err := src.Get(ctx, kind, owner, name)
	if err != nil {
		return err
	}
	if obj == nil {
		return fmt.Errorf("初始化声明不可读")
	}
	spec, err := decodeNodeExecuteOps(obj)
	if err != nil {
		return err
	}
	b := spec.Implementation.Bootstrap
	if b == nil || b.Initializer.AgentWorkRef == "" {
		return nil
	}
	if err := spec.Validate(); err != nil {
		return err
	}
	worker, err := initializerNode(ctx, src, scope, *n, b.Initializer)
	if err != nil {
		return err
	}
	n.PrerequisiteVersions = maps.Clone(worker.SchemeVersions)
	n.PrerequisiteVersions[n.PrerequisiteRef] = obj.ResourceVersion
	return nil
}

func initializerNode(ctx context.Context, src sessionpolicy.Reader, scope string, node workflow.NodeView, init nodeexecute.BootstrapAgent) (workflow.NodeView, error) {
	operation, err := initializerOperation(ctx, src, init)
	if err != nil {
		return workflow.NodeView{}, err
	}
	worker := workflow.NodeView{Name: node.Name, Phase: node.Phase, Unit: schemelib.NodeUnitAgent,
		Provider: workflow.ProviderOpenAICLI, Connector: init.Connector, AgentRef: init.AgentRef, AgentWorkRef: init.AgentWorkRef, Op: operation, ContextFields: []string{"result"}, Prompt: init.Prompt + initializerDecision}
	if init.AgentWorkRef != "" {
		if _, err := resolveWorker(ctx, src, scope, &worker); err != nil {
			return workflow.NodeView{}, err
		}
		if worker.Connector != init.Connector || worker.Op != operation {
			return workflow.NodeView{}, fmt.Errorf("初始化工作方案和声明的执行通道不匹配")
		}
	}
	return worker, nil
}
