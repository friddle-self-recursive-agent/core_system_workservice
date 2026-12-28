// nodeexecute_bridge.go —— nodeExecute 节点执行桥（core_design/concepts/node-execute.md v2）。
//
// 与 ops_bridge.go 同族非阻塞契约（锁外 goroutine 内执行，完成回执直接调 RunLog 同步方法）：
// run 落 unit=nodeExecute 节点 → 引擎挂起 → 本桥 RunNode 按 node.NodeExecute 取三型声明 →
// nodeexecute.Runner.Run（builtin/generated/script）→ 成功=产物 sha 入 run 上下文账
// （nodeExecute:<name>）+ NodeExecuteSignal 续行；失败=显式错误留挂起（缺口可见）。
// 执行桥直接调用 NodeExecute Runner，内置动作的连接器依赖在注册时注入。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/approvaldiff"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/nodeexecute"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/pageaudit"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"github.com/friddle-self-recursive-agent/core_system_workservice/secretstore"
	"gopkg.in/yaml.v3"
)

// nodeExecuteInvokeTimeout 单节点执行上限（generated 型含自实现等待——上限给足；超时=显式失败）。
// 缺省 5m；#270 B1 迁移——runGovernance.nodeExecute.timeout 声明可调（每次调用现读热刷新；
// env 形态 CORE_SYSTEM_NODEEXECUTE_TIMEOUT 兼容窗口兜底。page-audit 全站逐页截图+VLM 实测远超
// 300s——run 25673 实证 context deadline exceeded；全站审计属分钟级批量，缺省值只够单页）。
func nodeExecuteInvokeTimeout(sch *scheme.Scheme) time.Duration {
	return sch.RunGovernance().NodeExecuteTimeout
}

// routeMemoKey enumerate → audit 的路由清单上下文账键（同 run 内交接，不落全局态）。
const routeMemoKey = "page-audit:routes"

// verifyOutputDecls spec.runtime.verify 段 → pageaudit 输出声明投影（#274——每次审计/
// 汇总现读热刷新；nil scheme=纯缺省形态。pageaudit 不 import scheme，依赖方向保持装配层注入）。
// run<=0 时命名形态去占位段回退词根（ExpandReportName/ExpandPlanName 单点展开）。
func verifyOutputDecls(sch *scheme.Scheme, run int64) *pageaudit.OutputDecls {
	if sch == nil {
		return nil
	}
	c := sch.VerifyOutput()
	rw, pw := c.ReportWrite, c.PlanWrite
	return &pageaudit.OutputDecls{
		ReportWrite:    &rw,
		ReportName:     c.ExpandReportName(run),
		ReportTemplate: c.ReportTemplate,
		HasTemplate:    true,
		PlanWrite:      &pw,
		PlanName:       c.ExpandPlanName(run),
		Verdicts:       c.Verdicts,
	}
}

// nodeExecuteBridge workflow.NodeExecuteRunner 实现（cored 装配层注入 RunOptions.NodeExecuteRunner）。
type nodeExecuteBridge struct {
	designReady       chan struct{}
	runtimePermission atomic.Pointer[permission.System]
	documentSecrets   *secretstore.DocumentSecrets
	runs              *workflow.RunLog
	repo              repository.Repository
	secrets           secretResolver
	memo              *workflow.RunMemo
	events            interface {
		QueryEvents(opslog.EventQuery) ([]opslog.EventLog, error)
	}
	triggers atomic.Pointer[workflow.TriggerHub]
	runner   *nodeexecute.Runner
	logf     func(string, ...any)
	sch      *scheme.Scheme // runGovernance.nodeExecute.timeout 现读（#270 B1——nil=缺省兜底）
}

// RunNode 实现 workflow.NodeExecuteRunner（本函数即 goroutine 体内——advance 已包裹）。
func (b *nodeExecuteBridge) RunNode(run workflow.RunRecord, node workflow.NodeView) {
	logf := b.logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if b.runner == nil {
		b.done(run, "nodeExecute 执行器缺席（装配缺口）", false, "")
		return
	}
	// params=节点静态声明（nodeExecute 不派生 run.Involved 溯源——现场动作按声明值自足）。
	params := map[string]any{}
	for k, v := range node.Params {
		params[k] = v
	}
	// enumerate → audit 的上下文交接：enumerate 抓到的路由清单落 run 上下文账，
	// 下游 audit-pages 节点显式声明 routesFromMemo: true 才消费——节点自己写的 routes
	// 不被静默覆盖（声明值优先；交接是 opt-in，不是隐式改写）。
	if node.NodeExecute == "page-audit" && node.Op == "run" && b.memo != nil {
		if useMemo, _ := node.Params["routesFromMemo"].(bool); useMemo {
			if v, ok := b.memo.Get(run.Run, routeMemoKey); ok {
				params["routes"] = v
			}
		}
	}
	// 引擎侧上下文注入（builtin 动作拿不到 run 对象，只能从 params 读）：run/workflow/node
	// 供动作做幂等命名（如 VerifyReport 的 verify-report-run<run>）与留痕。
	params["run"] = run.Run
	if node.NodeExecute == "NodeExecuteOps/global/"+developerLoopJudge {
		params["replayOf"] = run.ReplayOf
	}
	params["workflow"] = run.Workflow
	params["node"] = node.Name
	for _, field := range node.ContextFields {
		if v, bound := run.BoundInput(field); bound {
			if len(v) == 0 {
				b.done(run, "交接产物不可读: "+field, false, "")
				return
			}
			params[field] = v
			continue
		}
		switch field {
		case "trigger":
			e, ok := b.nodeTrigger(run.EventID)
			if !ok && run.EventID == "" && node.NodeExecute == "NodeExecuteOps/global/"+developerLoopJudge {
				e.Type, e.Involved = run.Type, run.Involved
				ok = true
			}
			if !ok {
				b.done(run, "nodeExecute 触发事件不可读", false, "")
				return
			}
			params[field] = map[string]any{"id": e.EventID, "type": e.Type, "source": e.Source, "involved": e.Involved, "dedupKey": e.DedupKey, "note": innerDevOpsExecutionNote(e)}
		case "planItem":
			params[field] = nodeExecutePlanItem(run, b.memo)
		case "commits":
			params[field] = run.Relations.Commits
		case "diff", "result", "event":
			params[field] = nodeExecutionOutput(run, field)
		}
	}
	raw, err := json.Marshal(params)
	if err != nil {
		b.done(run, "nodeExecute params 编码失败: "+err.Error(), false, "")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), nodeExecuteInvokeTimeout(b.sch))
	defer cancel()
	// An overdue timer or a recovered node can run before the lifecycle
	// controller has attached. Only this action depends on that controller.
	if (node.NodeExecute == "NodeExecuteOps/global/"+nodeexecute.DesignLoop && node.Op == "reconcile" || node.NodeExecute == "NodeExecuteOps/global/"+nodeexecute.CollectorIntake && node.Op == "route") && b.designReady != nil {
		select {
		case <-b.designReady:
		case <-ctx.Done():
			b.done(run, "设计循环控制器启动超时", true, "blocked")
			return
		}
	}
	res := b.execute(ctx, run, node, raw)
	if res.SHA != "" && b.memo != nil {
		b.memo.Set(run.Run, "nodeExecute:"+node.NodeExecute, res.SHA)
	}
	if res.OK && node.NodeExecute == "page-audit" && node.Op == "enumerate" && b.memo != nil {
		var out struct {
			Routes []string `json:"routes"`
		}
		if json.Unmarshal(res.Output, &out) == nil && len(out.Routes) > 0 {
			b.memo.Set(run.Run, routeMemoKey, out.Routes)
		}
	}
	if !res.OK {
		logf("nodeExecute %s/%s 失败（workflow=%s run=%d）: %s", node.NodeExecute, node.Op, run.Workflow, run.Run, res.Error)
		b.done(run, truncateNote(res.Error), false, "")
		return
	}
	artifacts, err := executionOutputArtifacts(run, node, res.Output)
	if err != nil {
		b.done(run, err.Error(), false, "")
		return
	}
	note := strings.TrimSpace(res.SHA + " " + truncateNote(string(res.Output)))
	logf("nodeExecute %s/%s 完成（workflow=%s run=%d sha=%s reused=%v）", node.NodeExecute, node.Op, run.Workflow, run.Run, res.SHA, res.Reused)
	b.done(run, note, true, res.Decision, artifacts...)
}

func executionOutputArtifacts(run workflow.RunRecord, node workflow.NodeView, raw []byte) ([]workflow.NodeArtifact, error) {
	var results map[string]json.RawMessage
	var artifacts []workflow.NodeArtifact
	for _, key := range node.Outputs {
		switch key {
		case "planItem", "diff", "result", "event":
		default:
			// Custom fields belong to the bound agent. Other executors
			// retain their existing per-kind artifact handlers.
			if node.AgentWorkRef == "" && !run.Publishes(node.Phase, key) {
				continue
			}
		}
		if results == nil {
			if err := json.Unmarshal(raw, &results); err != nil {
				return nil, fmt.Errorf("节点输出必须为 JSON 对象")
			}
		}
		data := results[key]
		limit := 16 << 10
		if (node.AgentWorkRef != "" || run.Publishes(node.Phase, key)) && key != "result" && key != "planItem" && key != "diff" && key != "event" {
			limit = 256 << 10
			if workflow.RedactSecrets(string(data)) != string(data) {
				return nil, fmt.Errorf("工作产物 %s 含敏感信息", key)
			}
		}
		if len(data) == 0 || string(data) == "null" || len(data) > limit {
			return nil, fmt.Errorf("节点未返回可归档的 %s", key)
		}
		if key == "event" {
			var event struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(data, &event) != nil || event.ID != run.EventID || event.ID == "" {
				return nil, fmt.Errorf("节点事件产物必须引用本次触发事件")
			}
		}
		if key == "planItem" {
			var item map[string]any
			if json.Unmarshal(data, &item) != nil || len(item) == 0 {
				return nil, fmt.Errorf("planItem 必须是非空 JSON 对象")
			}
		}
		name := node.Name + ":" + key
		if node.AgentWorkRef != "" || run.Publishes(node.Phase, key) || node.Unit == schemelib.NodeUnitAgent {
			if attempt := workflow.DispatchID(run); attempt != "" {
				name += ":" + attempt
			}
		}
		artifacts = append(artifacts, workflow.NodeArtifact{Node: node.Name, Phase: node.Phase,
			Kind: schemelib.ArtifactKindNodeResult, Name: name, Role: key, Summary: string(data), Attempt: workflow.DispatchID(run)})
	}
	return artifacts, nil
}

func nodeExecutionOutput(run workflow.RunRecord, key string) json.RawMessage {
	for i := len(run.NodeArtifacts) - 1; i >= 0; i-- {
		artifact := run.NodeArtifacts[i]
		if artifact.Kind == schemelib.ArtifactKindNodeResult && (artifact.Role == key || artifact.Node+"."+artifact.Role == key) {
			return json.RawMessage(artifact.Summary)
		}
	}
	return nil
}

// Keep the revision read by the executor without persisting materialized credentials.
func recordNodeExecutionSource(runs *workflow.RunLog, run workflow.RunRecord, node workflow.NodeView, spec nodeexecute.NodeExecuteOps, role string) {
	if runs == nil || spec.ResourceVersion <= 0 {
		return
	}
	source, err := json.Marshal(map[string]any{
		"name": spec.ObjectName, "scope": spec.Scope, "revision": spec.ResourceVersion,
		"type": spec.Implementation.Type, "op": node.Op,
	})
	if err == nil {
		runs.RecordArtifact(run.Run, workflow.NodeArtifact{
			Node: node.Name, Phase: node.Phase, Kind: schemelib.ArtifactKindNodeExecutionSource, Scope: spec.Scope,
			Name: fmt.Sprintf("%s:%s:%s:%s:r%d", node.Name, role, spec.ObjectName, node.Op, spec.ResourceVersion),
			Role: role, Summary: string(source),
		})
	}
}

func (b *nodeExecuteBridge) execute(ctx context.Context, run workflow.RunRecord, node workflow.NodeView, raw json.RawMessage) nodeexecute.Result {
	ctx = withRunSystem(ctx, run)
	if (b.sch.DNSMaintenanceConfigured() || node.Op == scheme.DNSRecordUpsert) && scheme.DNSWrite(node.NodeExecute, node.Op) {
		return nodeexecute.Result{Error: "DNS 写入需要 scheme 授权的 ConnectOps 节点"}
	}
	spec, found, err := readNodeExecuteOps(ctx, b.repo, node.NodeExecute)
	if err != nil {
		return nodeexecute.Result{Error: err.Error()}
	}
	if run.HasReviewedInputs() {
		ref := "NodeExecuteOps/global/" + node.NodeExecute
		if found {
			ref = "NodeExecuteOps/" + spec.Scope + "/" + spec.ObjectName
		}
		if revision, pinned := node.SchemeVersions[ref]; !pinned || revision != spec.ResourceVersion {
			return nodeexecute.Result{Error: "NodeExecuteOps 与计划固定版本不符"}
		}
	}
	if found {
		if spec.Implementation.Type == nodeexecute.ImplBootstrap {
			return nodeexecute.Result{Error: "bootstrap 只能通过节点前置引用运行"}
		}
		if err := spec.Validate(); err != nil {
			return nodeexecute.Result{Error: err.Error()}
		}
		recordNodeExecutionSource(b.runs, run, node, spec, "source")
		values := make(map[string]string, len(spec.CredentialFiles))
		for name, ref := range spec.CredentialFiles {
			value, err := b.workflowCredential(ctx, run, node.Op, name, ref)
			if err != nil || value == "" {
				return nodeexecute.Result{Error: fmt.Sprintf("NodeExecution 凭据 %s 不可用", name)}
			}
			values[name] = value
		}
		if spec.Remote != nil || spec.Container != nil {
			return b.executeOnWorker(ctx, node.Op, spec, raw, values)
		}
		payload, cleanup, err := nodeexecute.MaterializeCredentials(raw, spec.CredentialFiles, values)
		if err != nil {
			return nodeexecute.Result{Error: err.Error()}
		}
		defer cleanup()
		return b.runner.RunDeclared(ctx, spec, node.Op, payload)
	}
	if !strings.Contains(node.NodeExecute, "/") {
		// Compiled capabilities can register their own built-in declarations.
		return b.runner.Run(ctx, node.NodeExecute, node.Op, raw)
	}
	return nodeexecute.Result{Error: fmt.Sprintf("NodeExecuteOps %q 不在对象库", node.NodeExecute)}
}

func (b *nodeExecuteBridge) executeOnWorker(ctx context.Context, op string, spec nodeexecute.NodeExecuteOps, raw json.RawMessage, values map[string]string) nodeexecute.Result {
	request := nodeexecute.WorkerRequest{Op: op, Input: raw, CredentialValues: values}
	if deadline, ok := ctx.Deadline(); ok {
		request.Deadline = &deadline
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return nodeexecute.Result{Error: "NodeExecution 输入不可编码"}
	}
	machine := spec.Remote
	spec.Remote = nil
	private, err := json.Marshal(spec)
	if err != nil {
		return nodeexecute.Result{Error: "NodeExecution 声明不可编码"}
	}
	var worker interface {
		InvokeWithRuntime(context.Context, string, json.RawMessage, json.RawMessage) ([]byte, error)
	}
	if machine == nil {
		worker = &connectors.CLIChannel{Binary: "nodeexecute-ops"}
	} else {
		binary := machine.Worker
		if binary == "" {
			binary = "/usr/local/bin/nodeexecute-ops"
		}
		channel, err := machineRuntimeChannel(ctx, b.repo, b.secrets, machine.Provider, binary)
		if err != nil {
			return nodeexecute.Result{Error: err.Error()}
		}
		worker = channel
	}
	reply, err := worker.InvokeWithRuntime(ctx, nodeexecute.WorkerOp, payload, private)
	if err != nil {
		return nodeexecute.Result{Error: err.Error()}
	}
	return nodeexecute.DecodeWorkerResult(reply)
}

func readNodeExecuteOps(ctx context.Context, repo repository.Repository, ref string) (nodeexecute.NodeExecuteOps, bool, error) {
	if repo == nil {
		return nodeexecute.NodeExecuteOps{}, false, nil
	}
	scope, name := "global", ref
	qualified := strings.Contains(ref, "/")
	if qualified {
		path, ok := strings.CutPrefix(ref, "NodeExecuteOps/")
		i := strings.LastIndexByte(path, '/')
		if !ok || i < 1 || i == len(path)-1 {
			return nodeexecute.NodeExecuteOps{}, false, fmt.Errorf("NodeExecuteOps 引用应为 NodeExecuteOps/<scope>/<name>")
		}
		scope, name = path[:i], path[i+1:]
	}
	obj, err := repo.Get(ctx, schemelib.KindNodeExecuteOps, scope, name)
	if err == nil {
		spec, decodeErr := decodeNodeExecuteOps(obj)
		return spec, true, decodeErr
	}
	if !errors.Is(err, repository.ErrNotFound) || qualified {
		return nodeexecute.NodeExecuteOps{}, false, err
	}
	// Existing unqualified references may identify a scoped object by spec.name.
	objs, err := repo.List(ctx, schemelib.KindNodeExecuteOps, "")
	if errors.Is(err, repository.ErrNotRegistered) {
		return nodeexecute.NodeExecuteOps{}, false, nil
	}
	if err != nil {
		return nodeexecute.NodeExecuteOps{}, false, err
	}
	var match nodeexecute.NodeExecuteOps
	for _, obj := range objs {
		spec, decodeErr := decodeNodeExecuteOps(obj)
		if obj.Name != name && spec.Name != name {
			continue
		}
		if decodeErr != nil {
			return nodeexecute.NodeExecuteOps{}, false, decodeErr
		}
		if match.Name != "" {
			return nodeexecute.NodeExecuteOps{}, false, fmt.Errorf("NodeExecuteOps %q 有多个匹配，请指定 scope", name)
		}
		match = spec
	}
	return match, match.Name != "", nil
}

func (b *nodeExecuteBridge) nodeTrigger(id string) (opslog.EventLog, bool) {
	if id != "" && b.events != nil {
		rows, err := b.events.QueryEvents(opslog.EventQuery{EventID: id, Limit: 1, ShowInfra: true})
		if err == nil && len(rows) == 1 {
			return rows[0], true
		}
	}
	// Event bus delivery can reach the first workflow node before archival completes.
	if hub := b.triggers.Load(); id != "" && hub != nil {
		records := hub.State().Records
		for i := len(records) - 1; i >= 0; i-- {
			rec := records[i]
			if rec.EventID == id {
				return opslog.EventLog{EventID: rec.EventID, Type: rec.Type, Source: rec.Source,
					Involved: rec.Involved, DedupKey: rec.DedupKey, Note: rec.Note}, true
			}
		}
	}
	return opslog.EventLog{}, false
}

func nodeExecutePlanItem(run workflow.RunRecord, memo *workflow.RunMemo) map[string]any {
	var item map[string]any
	if json.Unmarshal(nodeExecutionOutput(run, "planItem"), &item) == nil && len(item) > 0 {
		return item
	}
	if memo != nil {
		if item := memo.GetMap(run.Run, "planItem"); len(item) > 0 {
			return item
		}
	}
	return nil
}

// done 回执续行（runs 缺席=装配序缺口——留挂起显式注记，不静默不崩溃）。
func (b *nodeExecuteBridge) done(run workflow.RunRecord, note string, ok bool, decision string, artifacts ...workflow.NodeArtifact) {
	if b.runs == nil {
		fmt.Fprintf(os.Stderr, "cored: nodeExecute 桥回执缺席 runs（装配序缺口——run=%d 留挂起）: %s\n", run.Run, note)
		return
	}
	b.runs.CompleteNodeExecution(run, note, ok, decision, artifacts)
}

// loadNodeExecuteOps 从文档库读 NodeExecuteOps 对象→注册进执行器（声明面权威；损坏/未注册
// kind=跳过并 stderr 显式注记）。builtin 动作由代码侧 RegisterBuiltin 提供。
func decodeNodeExecuteOps(obj *repository.Object) (nodeexecute.NodeExecuteOps, error) {
	var wrapped struct {
		Spec *nodeexecute.NodeExecuteOps `yaml:"spec"`
	}
	if err := yaml.Unmarshal(obj.Content, &wrapped); err != nil {
		return nodeexecute.NodeExecuteOps{}, fmt.Errorf("NodeExecuteOps 声明不可读")
	}
	if wrapped.Spec == nil {
		wrapped.Spec = &nodeexecute.NodeExecuteOps{}
		if err := yaml.Unmarshal(obj.Content, wrapped.Spec); err != nil {
			return nodeexecute.NodeExecuteOps{}, fmt.Errorf("NodeExecuteOps 声明不可读")
		}
	}
	spec := *wrapped.Spec
	if spec.Name == "" {
		spec.Name = obj.Name
	}
	spec.Scope = obj.Scope
	spec.ObjectName = obj.Name
	spec.ResourceVersion = obj.ResourceVersion
	return spec, nil
}

// builtinDeps 内置动作的装配依赖（文档库=报告入库/汇总读面；judge=VLM 判定面；State=引擎状态注入面；均可不挂）。
type builtinDeps struct {
	Repo             repository.Repository
	Judge            pageaudit.Judger
	State            pageaudit.ServerStateProvider // #327 引擎侧量化状态查询面（run 挂起原因/放行事件/待审批数/节点到达数）
	Logf             func(string, ...any)
	Chrome           string
	Secrets          connectors.SecretStore // secret: 引用解析（authSecret → Cookie / 网关 key）
	Sch              *scheme.Scheme         // #270 B5：runtime.pageAudit.evidenceDir 现读（nil=env 兜底/空）
	WorkflowDecision connectors.OpsConnector
}

// registerBuiltinNodeExecutes 引擎内置动作（builtin 三型之一——无对外通道/授权协议；
// 随 core 编译，声明对象经 loadNodeExecuteOps 注册后即可命中）。
func registerBuiltinNodeExecutes(runner *nodeexecute.Runner, deps builtinDeps) {
	if runner == nil {
		return
	}
	runner.RegisterBuiltin(nodeexecute.DesignLoop, "simulate", nodeexecute.SimulateDesignLoop)
	// A read-only server has no lifecycle worker. Finish the tick explicitly
	// so a dormant controller cannot leave a permanently suspended run.
	runner.RegisterBuiltin(nodeexecute.DesignLoop, "reconcile", func(context.Context, string, json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`{"decision":"blocked","result":{"reason":"系统同步控制器未启用"}}`), nil
	})
	runner.RegisterBuiltin("issue-rules", "simulate", nodeexecute.SimulateIssueRules)
	runner.RegisterBuiltin("workload-incident-judge", "judge", func(ctx context.Context, op string, input json.RawMessage) (json.RawMessage, error) {
		if deps.Sch != nil {
			monitor, _ := deps.Sch.InnerDevOpsRuntime()["monitor"].(map[string]any)
			policy, configured := monitor["judge"]
			if configured {
				var params map[string]any
				if err := json.Unmarshal(input, &params); err != nil || params == nil {
					return nil, fmt.Errorf("监控判定缺少输入对象")
				}
				params["judgePolicy"] = policy
				var err error
				input, err = json.Marshal(params)
				if err != nil {
					return nil, fmt.Errorf("监控判定无法读取 Scheme 规则: %w", err)
				}
			}
		}
		return judgeInnerDevOps(ctx, op, input)
	})
	runner.RegisterBuiltin(developerLoopJudge, "judge", judgeDeveloperLoop(deps.Repo, deps.WorkflowDecision, deps))
	runner.RegisterBuiltin("cored-bug-report", "judge", judgeSelfBug)
	runner.RegisterBuiltin("cored-bug-report", "issue", reportSelfBug())
	logf := deps.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	runner.RegisterBuiltin("echo", "run", func(_ context.Context, _ string, input json.RawMessage) (json.RawMessage, error) {
		if len(input) == 0 {
			return json.RawMessage(`{}`), nil
		}
		return input, nil
	})
	// page-audit/run —— 页面审计执行面（起 chrome → 逐路由截图 + 量化指标 → 规则+VLM 判定
	// → VerifyReport 入库）。params 见 pageaudit.Input（JSON 键名即节点 params 键名）。
	runner.RegisterBuiltin("page-audit", "run", func(ctx context.Context, _ string, input json.RawMessage) (json.RawMessage, error) {
		var in pageaudit.Input
		if len(input) > 0 {
			if err := json.Unmarshal(input, &in); err != nil {
				return nil, fmt.Errorf("page-audit params 解析失败: %w", err)
			}
		}
		// 鉴权 cookie：secret: 引用在装配层解析（params 只留引用，明文不落声明）。
		if err := resolveAuditAuth(&in, deps); err != nil {
			return nil, err
		}
		if in.EvidenceDir == "" {
			// #270 B5：runtime.pageAudit.evidenceDir（env 形态兜底在 FacesOver 内）。
			in.EvidenceDir = deps.Sch.FacesOver(scheme.FacesConfig{}).PageAuditDir
		}
		d := pageaudit.Deps{Judge: deps.Judge, State: deps.State, Logf: logf, Chrome: deps.Chrome, Out: verifyOutputDecls(deps.Sch, in.Run)}
		if deps.Repo != nil {
			d.Apply = nodeExecuteApplier{repo: deps.Repo, logf: logf}
		}
		res, err := pageaudit.Run(ctx, in, d)
		if err != nil {
			// 预算到点（ctx 取消）≠ 普通失败：错误形态已带 progress={done,total}
			// （pageaudit.Run 取消返回时填），原样透传——triage 据此判「预算不足」vs
			// 「页面真失败」，run 在预算内自报失败收敛，不等 sweep 兜底粗杀。
			if res.Cancelled {
				return nil, fmt.Errorf("page-audit 预算到点收口: %w", err)
			}
			return nil, fmt.Errorf("page-audit 执行失败: %w", err)
		}
		out, _ := json.Marshal(map[string]any{
			"report": res.Name, "pages": res.Pages, "ok": res.OK,
			"fail": res.Fail, "missing": res.Missing,
			"p0": res.P0, "p1": res.P1, "p2": res.P2,
			"progress": map[string]int{"done": res.Done, "total": res.Total},
		})
		return out, nil
	})
	// page-audit/enumerate —— 页面枚举执行面（起渲染面 → 侧栏/站内链接抓路由 → 声明并集）。
	// 产物只含 routes（不截图不判定）；路由清单由 bridge 落 run 上下文账，供 audit-pages 消费。
	runner.RegisterBuiltin("page-audit", "enumerate", func(ctx context.Context, _ string, input json.RawMessage) (json.RawMessage, error) {
		var in pageaudit.Input
		if len(input) > 0 {
			if err := json.Unmarshal(input, &in); err != nil {
				return nil, fmt.Errorf("page-audit enumerate params 解析失败: %w", err)
			}
		}
		if err := resolveAuditAuth(&in, deps); err != nil {
			return nil, err
		}
		d := pageaudit.Deps{Logf: logf, Chrome: deps.Chrome}
		routes, err := pageaudit.Enumerate(ctx, in, d)
		if err != nil {
			return nil, err
		}
		out, _ := json.Marshal(map[string]any{"routes": routes, "count": len(routes)})
		return out, nil
	})
	// page-audit/triage —— 审计汇总执行面（读 VerifyReport → 落 WorkflowPlan + decision）。
	// decision=all-compliant 时驱动 Planning→Reporting 分叉边（不触发修复流程）。
	runner.RegisterBuiltin("page-audit", "triage", func(ctx context.Context, _ string, input json.RawMessage) (json.RawMessage, error) {
		var in pageaudit.TriageInput
		if len(input) > 0 {
			if err := json.Unmarshal(input, &in); err != nil {
				return nil, fmt.Errorf("page-audit triage params 解析失败: %w", err)
			}
		}
		d := pageaudit.Deps{Logf: logf, Get: nodeExecuteGetter{repo: deps.Repo}, Out: verifyOutputDecls(deps.Sch, in.Run)}
		if deps.Repo != nil {
			d.Apply = nodeExecuteApplier{repo: deps.Repo, logf: logf}
		}
		res, err := pageaudit.Triage(ctx, in, d)
		if err != nil {
			return nil, err
		}
		out, _ := json.Marshal(res)
		return out, nil
	})
}

// resolveAuditAuth 审计会话认证凭据解析（#390）。优先级：
//  1. authCookie 显式 cookie 形态（name=value，直用）；
//  2. authSecret 引用式（旧形态，兼容）；
//  3. auditAuth.tokenRef 引用式（#390 新形态：auditAuth: {tokenRef: secret:...}）；
//  4. 缺省=运行实例自身 bootstrap token（env CORE_SYSTEM_AUTH_TOKEN）组 core_token cookie
//     ——本机审计本机，天然有权过 #325/#347 统一认证闸。
//
// 解析值容忍裸 token（无 "=" 即视为 token 本体，组 core_token=<t>）；token 明文只进
// CDP cookie 注入，不进日志/声明/错误形态。
func resolveAuditAuth(in *pageaudit.Input, deps builtinDeps) error {
	resolve := func(ref, label string) error {
		v, err := connectors.ResolveSecret(ref, deps.Secrets, nil)
		if err != nil {
			return fmt.Errorf("page-audit %s 解析失败（%s）: %w", label, ref, err)
		}
		in.AuthCookie = auditCookieValue(v)
		return nil
	}
	switch {
	case in.AuthCookie != "":
		return nil
	case in.AuthSecret != "":
		return resolve(in.AuthSecret, "authSecret")
	case in.AuditAuth != nil && strings.TrimSpace(in.AuditAuth.TokenRef) != "":
		return resolve(strings.TrimSpace(in.AuditAuth.TokenRef), "auditAuth.tokenRef")
	default:
		if c := pageaudit.BootstrapTokenCookie(); c != "" {
			in.AuthCookie = c
		}
		return nil
	}
}

// auditCookieValue 解析值 → cookie 形态：已带 name= 原样；裸 token 组 core_token=<t>。
func auditCookieValue(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || strings.Contains(v, "=") {
		return v
	}
	return pageaudit.CoreTokenCookieName + "=" + v
}

// visionJudge pageaudit.Judger 的实现：Provider 多模态 chat（taskModelMapping[page-audit]）。
type visionJudge struct{ g *approvaldiff.Generator }

func (v visionJudge) Judge(ctx context.Context, sys, user string, images []string) (string, error) {
	if v.g == nil {
		return "", fmt.Errorf("VLM 判定面未挂接（Provider 装配缺席）")
	}
	return v.g.ChatVision(ctx, "page-audit", sys, user, images)
}

// nodeExecuteApplier 报告入库面（repository.Write；fieldManager=page-audit 便于审计追溯）。
type nodeExecuteApplier struct {
	repo repository.Repository
	logf func(string, ...any)
}

func (a nodeExecuteApplier) Apply(ctx context.Context, kind, name string, content []byte) error {
	rv, action, err := a.repo.Write(ctx, &repository.Object{
		Kind: kind, Scope: "global", Name: name, Content: content,
	}, "page-audit", "page-audit:"+name)
	if err != nil {
		return err
	}
	if a.logf != nil {
		a.logf("page-audit 报告入库 %s/%s rv=%d action=%s", kind, name, rv, action)
	}
	return nil
}

// nodeExecuteGetter 对象只读面（triage 读 VerifyReport；repository.Get 的最小投影）。
type nodeExecuteGetter struct{ repo repository.Repository }

func (g nodeExecuteGetter) Read(ctx context.Context, kind, scope, name string) ([]byte, error) {
	if g.repo == nil {
		return nil, fmt.Errorf("对象库未挂载")
	}
	o, err := g.repo.Get(ctx, kind, scope, name)
	if err != nil {
		return nil, err
	}
	return o.Content, nil
}

// nodeExecuteAuditState pageaudit.ServerStateProvider 的 cored 装配实现（#327 盲区 3）：
// 优先读内存环 RunLog，缺席回查 rt_run_records，向页面审计注入真实引擎状态事实
// （挂起原因 / 已发生放行事件 / 待审批项数 / 节点到达数）。
type nodeExecuteAuditState struct {
	runs    *workflow.RunLog
	rtStore runtimestore.Store
}

func (s *nodeExecuteAuditState) StateForRoute(_ context.Context, route string) (*pageaudit.ServerState, error) {
	if s == nil {
		return nil, nil
	}
	target := pageaudit.ParseRouteTarget(route)
	if target.Kind == "" {
		return nil, nil
	}
	var allRuns []workflow.RunRecord
	if s.runs != nil {
		allRuns = s.runs.State().Runs
	}
	switch {
	case target.RunID > 0:
		rec, ok := s.findRun(allRuns, target.RunID)
		if !ok {
			return nil, nil
		}
		return buildAuditServerState(rec), nil
	case target.Kind == "approvals":
		pending := 0
		for _, r := range allRuns {
			if isRunAwaitingHuman(r) {
				pending++
			}
		}
		return &pageaudit.ServerState{PendingApprovals: pending}, nil
	case target.Kind == "issue" && target.IssueNo > 0:
		needle := fmt.Sprintf("#%d", target.IssueNo)
		repoNeedle := ""
		if target.Repo != "" {
			repoNeedle = target.Repo + needle
		}
		for i := len(allRuns) - 1; i >= 0; i-- {
			r := allRuns[i]
			if (repoNeedle != "" && strings.Contains(r.Involved, repoNeedle)) ||
				(repoNeedle == "" && strings.HasSuffix(r.Involved, needle)) {
				st := buildAuditServerState(r)
				st.IssueConsumed = "consumed"
				return st, nil
			}
		}
		return &pageaudit.ServerState{IssueConsumed: "pending"}, nil
	default:
		return nil, nil
	}
}

func (s *nodeExecuteAuditState) findRun(allRuns []workflow.RunRecord, runID int64) (workflow.RunRecord, bool) {
	for _, r := range allRuns {
		if r.Run == runID {
			return r, true
		}
	}
	if s.rtStore == nil {
		return workflow.RunRecord{}, false
	}
	since := runID - 1
	if since < 0 {
		since = 0
	}
	rows, err := s.rtStore.ListRuns(5, since)
	if err != nil {
		return workflow.RunRecord{}, false
	}
	for _, row := range rows {
		if row.Run != runID {
			continue
		}
		var hist []workflow.HistoryRow
		_ = json.Unmarshal([]byte(row.HistoryJSON), &hist)
		rec := workflow.RunRecord{
			Run: row.Run, Workflow: row.Workflow, Phase: row.Phase, Status: row.Status,
			History: hist, Involved: row.Involved,
		}
		var spec schemelib.RunRecordSpec
		if json.Unmarshal([]byte(row.SpecJSON), &spec) == nil {
			rec.SuspendWhy = spec.SuspendWhy
			_ = json.Unmarshal([]byte(spec.Interventions), &rec.Interventions)
		}
		return rec, true
	}
	return workflow.RunRecord{}, false
}

func buildAuditServerState(rec workflow.RunRecord) *pageaudit.ServerState {
	st := &pageaudit.ServerState{
		RunID:      rec.Run,
		Workflow:   rec.Workflow,
		Phase:      rec.Phase,
		Status:     rec.Status,
		SuspendWhy: rec.SuspendWhy,
	}
	seenRel := map[string]bool{}
	addRel := func(ev pageaudit.ReleaseEvent) {
		key := ev.On + "|" + ev.Actor + "|" + ev.At
		if seenRel[key] {
			return
		}
		seenRel[key] = true
		st.ReleaseEvents = append(st.ReleaseEvents, ev)
	}
	reached := map[string]bool{}
	for _, h := range rec.History {
		if h.From != "" {
			reached[h.From] = true
		}
		if h.To != "" {
			reached[h.To] = true
		}
		if isReleaseHistoryRow(h) {
			addRel(pageaudit.ReleaseEvent{
				On: h.On, Actor: h.Actor, From: h.From, To: h.To, At: h.At, Note: h.Note,
			})
		}
	}
	if rec.Phase != "" {
		reached[rec.Phase] = true
	}
	for _, iv := range rec.Interventions {
		if isReleaseIntervention(iv) {
			addRel(pageaudit.ReleaseEvent{
				On: iv.Kind, Actor: iv.Actor, From: iv.Phase, At: iv.At, Note: iv.Content,
			})
		}
	}
	st.ReachedNodes = len(reached)
	if isRunAwaitingHuman(rec) && !releasedAtCurrentPhase(rec) {
		st.PendingApprovals = 1
	}
	return st
}

// releasedAtCurrentPhase 判断当前相位是否已有放行留痕（如 grant-memory 放行于本相位，
// 区别于更早相位的历史审批放行）。
func releasedAtCurrentPhase(rec workflow.RunRecord) bool {
	for i := len(rec.History) - 1; i >= 0; i-- {
		h := rec.History[i]
		if isReleaseHistoryRow(h) && (rec.Phase == "" || h.From == rec.Phase || h.To == rec.Phase) {
			return true
		}
		if h.To == rec.Phase && h.From != rec.Phase {
			break // 倒序碰到进入当前相位的迁移行即止（更早相位的放行不算本次挂起的放行）
		}
	}
	for i := len(rec.Interventions) - 1; i >= 0; i-- {
		iv := rec.Interventions[i]
		if isReleaseIntervention(iv) && (rec.Phase == "" || iv.Phase == "" || iv.Phase == rec.Phase) {
			return true
		}
	}
	return false
}

func isReleaseHistoryRow(h workflow.HistoryRow) bool {
	if strings.EqualFold(strings.TrimSpace(h.Actor), "grant-memory") {
		return true
	}
	switch strings.TrimSpace(h.On) {
	case workflow.EdgeGrantRemembered, schemelib.EventTypeApprovalGranted, "manual-resume", "auto-approved", "self-approved":
		return true
	}
	return false
}

func isReleaseIntervention(iv workflow.HumanIntervention) bool {
	switch strings.TrimSpace(iv.Kind) {
	case workflow.InterventionGrantRemembered,
		workflow.InterventionApprovalGranted,
		workflow.InterventionApprovalDelegated,
		workflow.InterventionApprovalSelf,
		workflow.InterventionManualResume:
		return true
	}
	return false
}

func isRunAwaitingHuman(r workflow.RunRecord) bool {
	if r.Status != workflow.RunSuspended {
		return false
	}
	why := strings.TrimSpace(r.SuspendWhy)
	return why == "" || why == workflow.SuspendEscalate
}
