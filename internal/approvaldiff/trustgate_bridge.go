// trustgate_bridge.go —— BUG-014 信任闸的装配桥（issue #43）。
//
// 实际通路（issue 原文）：connectops-gh → watch 桥/GhIssueEvent → batch-judge
// → briefing 原文直拼进 developer-system 会话。本文件在 **briefing 注入前** 插入
// scheme.TrustGatePolicy 检验闸：外部内容先过 code/agent 闸，消毒后再进 LLM 上下文；
// 留痕走 DocumentDiff（run/审批面板可见）+ 可注入的 TrustEventSink（事件流同屏）。
//
// 零翻转：Workflow 未声明 trustGate / 源 ConnectorOps 显式 trusted / skipFor 命中
// → 原样透传；一旦声明点亮，闸的保守缺省由 scheme 包保证。
package approvaldiff

import (
	"context"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// TrustEventSink 信任闸留痕事件出口（装配层注入 eventpub.Publisher；nil=只落
// DocumentDiff + 日志，零外部依赖不翻转主链路）。
type TrustEventSink interface {
	PublishTrustTrace(run int64, workflowName string, traces []scheme.TrustTrace) error
}

// TrustGateForWorkflow 从 Workflow 对象读 spec.trustGate（装配层/桥共用入口；
// scope=global|builtin 依次查，缺席=零翻转）。
func TrustGateForWorkflow(ctx context.Context, repo repository.Repository, workflowName string) (scheme.TrustGatePolicy, bool) {
	if repo == nil || strings.TrimSpace(workflowName) == "" {
		return scheme.TrustGatePolicy{}, false
	}
	for _, scope := range []string{"global", "builtin"} {
		o, err := repo.Get(ctx, schemelib.KindWorkflow, scope, workflowName)
		if err != nil || o == nil {
			continue
		}
		var d schemelib.SpecDocument[map[string]any]
		if err := yaml.Unmarshal(o.Content, &d); err != nil {
			continue
		}
		if p, ok := scheme.WorkflowTrustGate(d.Spec); ok {
			return p, true
		}
	}
	return scheme.TrustGatePolicy{}, false
}

// sourceTrustRef 从 run.Involved / workflow 声明推外部源 ref（GH 类连接器为缺省）。
func sourceTrustRef(workflowName string) string {
	if strings.Contains(workflowName, "release") {
		return "connectops-gh"
	}
	return "connectops-gh"
}

// sourceIsTrusted 源 ConnectorOps 是否显式 trusted（缺省/缺席=external 防呆）。
func sourceIsTrusted(ctx context.Context, repo repository.Repository, ref string) bool {
	if ref == "" {
		return false
	}
	if repo == nil {
		return scheme.IsBuiltinInternalConnector(ref)
	}
	o, err := repo.Get(ctx, schemelib.KindConnectorOps, "global", ref)
	if err != nil || o == nil {
		return scheme.IsBuiltinInternalConnector(ref)
	}
	var d schemelib.SpecDocument[map[string]any]
	if err := yaml.Unmarshal(o.Content, &d); err != nil {
		return scheme.IsBuiltinInternalConnector(ref)
	}
	return scheme.EffectiveConnectorTrustLevel(d.Spec, ref) == scheme.TrustLevelTrusted
}

// skipForHit skipFor 引用命中（精确 ref 或 kind/name 两段形态）。
func skipForHit(p scheme.TrustGatePolicy, ref string) bool {
	for _, skip := range p.SkipFor {
		if skip == ref || strings.HasSuffix(skip, "/"+ref) || strings.HasSuffix(ref, "/"+skip) {
			return true
		}
	}
	return false
}

// gateBriefing batch-judge briefing 注入前过闸。
// 返回 (已消毒 JSON, 可见留痕条)——notice 单独返回而非拼进 JSON，保证下游
// annotateIssueBatch 仍能解析行结构（#40 处理状态注入零翻转）。
func (r *Runner) gateBriefing(ctx context.Context, run workflow.RunRecord, node workflow.NodeView, issues []byte) ([]byte, string) {
	p, ok := TrustGateForWorkflow(ctx, r.planRepo(), run.Workflow)
	if !ok && r.GateScheme != nil {
		// Scheme Adapter 兜底（对象级未声明时读 adapters.trustGate；scheme.yaml 未注册该行=零翻转）。
		p, ok = r.GateScheme.TrustGateAdapter()
	}
	if !ok {
		return issues, ""
	}
	ref := sourceTrustRef(run.Workflow)
	if sourceIsTrusted(ctx, r.planRepo(), ref) || skipForHit(p, ref) {
		return issues, ""
	}
	gated, result := scheme.GateExternalJSON(ctx, issues, p, scheme.GateOptions{})
	if !result.HasSanitized() {
		return issues, ""
	}
	notice := result.VisibleNotice()
	r.recordTrustTrace(ctx, run, node, p, result)
	return gated, notice
}

// GateServiceBriefingText 装配层在 service-session / contextPassing 注入前对单段
// 外部文本过闸的公开入口（cmd/cored/service_bridge.go briefing["issue"] 等调用点）。
// 返回 (消毒后文本, 可见留痕条)；闸门未点亮/源可信=原样透传空留痕。
func GateServiceBriefingText(ctx context.Context, repo repository.Repository, workflowName, field, text string) (string, string) {
	p, ok := TrustGateForWorkflow(ctx, repo, workflowName)
	if !ok || sourceIsTrusted(ctx, repo, sourceTrustRef(workflowName)) || skipForHit(p, sourceTrustRef(workflowName)) {
		return text, ""
	}
	result := scheme.GateExternalText(ctx, field, text, p, scheme.GateOptions{})
	if !result.HasSanitized() {
		return text, ""
	}
	return result.Text, result.VisibleNotice()
}

// recordTrustTrace 留痕三件套：DocumentDiff 审计文档（run 面板可见）+ 日志 +
// 可选事件出口。审计只写 digest/动作，绝不把注入原文二次写回。
func (r *Runner) recordTrustTrace(ctx context.Context, run workflow.RunRecord, node workflow.NodeView, p scheme.TrustGatePolicy, result scheme.GateResult) {
	repo := r.planRepo()
	docName := fmt.Sprintf("trustgate-%s-run%d", node.Name, run.Run)
	var b strings.Builder
	b.WriteString("【trustGate 外部内容检验留痕（BUG-014 / issue #43）】\n")
	fmt.Fprintf(&b, "- run: %d\n- workflow: %s\n- node: %s\n- mode: %s\n- onReject: %s\n",
		run.Run, run.Workflow, node.Name, p.Mode, p.OnReject)
	b.WriteString("- 处置：外部内容已过闸，指令性片段降级为转义引用；以下只记摘要，不记原文。\n")
	for _, t := range result.Traces {
		if t.Action == scheme.GateActionPass {
			continue
		}
		fmt.Fprintf(&b, "- %s | %s | %s | digest=%s\n", t.Field, t.Action, t.Reason, t.Digest)
	}
	if repo != nil {
		content := "apiVersion: core/v1\nkind: DocumentDiff\nmetadata:\n  name: " + docName +
			"\n  scope: global\n  labels: {core/origin: workflow-engine}\nspec:\n  target: " +
			quoteYAML(run.Involved) + "\n  run: " + fmt.Sprint(run.Run) + "\n  agent: ops_core_inner_agent\n  node: " +
			node.Name + "\n  op: trust-gate\n  verdict: |\n" + indentBlock(b.String(), "    ")
		if _, _, err := repo.Write(ctx, &repository.Object{
			Kind: schemelib.KindDocumentDiff, Scope: "global", Name: docName, Content: []byte(content),
		}, "workflow-engine", "trust-gate:run:"+fmt.Sprint(run.Run)); err != nil {
			r.G.trace("trustgate audit write-fail " + docName + ": " + err.Error())
		} else {
			r.G.trace("trustgate audit saved " + docName + " traces=" + fmt.Sprint(len(result.Traces)))
		}
	}
	if r.G != nil && r.G.Logf != nil {
		r.G.Logf("trustgate: run %d 外部内容消毒 %d 处（审计=%s）", run.Run, len(result.Traces), docName)
	}
	if r.TrustEvents != nil {
		if err := r.TrustEvents.PublishTrustTrace(run.Run, run.Workflow, result.Traces); err != nil {
			r.G.trace("trustgate event-fail " + err.Error())
		}
	}
}
