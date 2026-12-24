// triage.go —— 审计汇总动作（nodeExecute builtin page-audit/triage 的实现）。
//
// 输入 = page-audit/run 落的 VerifyReport；输出 = WorkflowPlan（逐页逐项，带证据与差在哪）
// + decision 判断词。decision 的语义直接对 side 声明里的分叉边：
//   - 全合规（每页 verdict=ok）= "all-compliant" → Planning on all-compliant → Reporting
//     （不触发修复流程——审计的价值是「有问题才修」，没问题不打扰开发链）；
//   - 有任何 fail/evidence_missing/design_missing = 空词 → 机械 advance → Executing（dev-flow）。
//
// 纪律：报告缺席/无页面=显式失败（节点留挂起、缺口可见），绝不把「没读到报告」当成「全部合规」。
package pageaudit

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// ObjectGetter 只读对象正文面（cored 装配层用 repository.Get 实现；nil=汇总直接显式失败）。
type ObjectGetter interface {
	Read(ctx context.Context, kind, scope, name string) ([]byte, error)
}

// TriageInput 汇总动作输入（来自 node params + 引擎注入的 run）。
type TriageInput struct {
	Run        int64  `json:"run"`
	Workflow   string `json:"workflow"`
	ReportName string `json:"reportName"`
	PlanName   string `json:"planName"`
}

// TriageItem WorkflowPlan 计划项（与 approvaldiff planItem 的 JSON 形态兼容：key/title/action/
// reason/risk/involved/surface/clusterTag——下游 fanout/merge 读面不区分产物来源）。
type TriageItem struct {
	Key        string `json:"key"`
	Title      string `json:"title,omitempty"`
	Action     string `json:"action"`
	Reason     string `json:"reason,omitempty"`
	Risk       string `json:"risk,omitempty"`
	Involved   string `json:"involved,omitempty"`
	Surface    string `json:"surface,omitempty"`
	ClusterTag string `json:"clusterTag,omitempty"`
}

// TriageResult 汇总结果摘要（bridge 落 run 上下文账 + 完成回执注记）。
type TriageResult struct {
	Decision string       `json:"decision"` // all-compliant | ""（空=机械 advance 进修复）
	Report   string       `json:"report"`
	Plan     string       `json:"plan"`
	Pages    int          `json:"pages"`
	OK       int          `json:"ok"`
	Fail     int          `json:"fail"`
	Missing  int          `json:"missing"`
	Items    int          `json:"items"`
	ItemsOut []TriageItem `json:"-"`
}

// Triage 读 VerifyReport → 生成 WorkflowPlan → 返回决策词。
func Triage(ctx context.Context, in TriageInput, deps Deps) (TriageResult, error) {
	logf := deps.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if deps.Get == nil {
		return TriageResult{}, fmt.Errorf("page-audit triage: 对象读面未挂接（无法读 VerifyReport）")
	}
	if deps.Apply == nil && (deps.Out == nil || deps.Out.PlanWriteFace()) {
		return TriageResult{}, fmt.Errorf("page-audit triage: 对象写面未挂接（无法落 WorkflowPlan）")
	}
	if strings.TrimSpace(in.ReportName) == "" && in.Run <= 0 &&
		(deps.Out == nil || deps.Out.ReportName == "") {
		return TriageResult{}, fmt.Errorf("page-audit triage: 缺 reportName 且无 run 号（不知道汇总哪份报告）")
	}
	// #274 声明面：报告名/计划名单点优先级 params 显式 > scheme verify 声明 > 缺省形态。
	reportName := deps.Out.ReportNameOr(in.ReportName, in.Run)
	raw, err := deps.Get.Read(ctx, schemelib.KindVerifyReport, DefaultScope, reportName)
	if err != nil {
		return TriageResult{}, fmt.Errorf("page-audit triage: 读 VerifyReport/%s/%s 失败: %w", DefaultScope, reportName, err)
	}
	var report Report
	if err := yaml.Unmarshal(raw, &report); err != nil {
		return TriageResult{}, fmt.Errorf("page-audit triage: VerifyReport/%s 解析失败: %w", reportName, err)
	}
	if len(report.Spec.Pages) == 0 {
		return TriageResult{}, fmt.Errorf("page-audit triage: VerifyReport/%s 无 pages（审计没产出可汇总的页面结论）", reportName)
	}

	res := TriageResult{Report: reportName, Pages: len(report.Spec.Pages)}
	var items []TriageItem
	var failNotes []string
	known := func(v string) bool {
		if deps.Out != nil && deps.Out.Verdicts != nil {
			return deps.Out.VerdictKnown(v) // 声明词表（闭合——表外词=证据缺失口径）
		}
		switch v {
		case "ok", "fail", "evidence_missing", "design_missing":
			return true
		}
		return false
	}
	for _, p := range report.Spec.Pages {
		switch {
		case p.Verdict == "ok":
			res.OK++
		case p.Verdict == "fail":
			res.Fail++
		case known(p.Verdict):
			res.Missing++ // evidence_missing / design_missing
		default:
			// 拼错/词表外 verdict 按「非合规」计（不静默当 ok）。
			res.Missing++
		}
		if p.Verdict == "ok" {
			continue
		}
		it := TriageItem{
			Key:        strings.TrimSpace(p.Route),
			Title:      "页面不满足设计：" + p.Route,
			Action:     "fix",
			Risk:       severityRisk(p.Findings),
			Involved:   "VerifyReport/global/" + reportName,
			Surface:    "ui",
			ClusterTag: "ui",
		}
		if it.Key == "" {
			it.Key = "page-" + fmt.Sprint(len(items)+1)
		}
		var why []string
		for _, f := range p.Findings {
			why = append(why, fmt.Sprintf("[%s/%s] %s（证据：%s；依据：%s；验收：%s）",
				f.Dimension, f.Severity, f.What, f.Evidence, f.DesignRef, f.Acceptance))
		}
		if len(why) == 0 {
			why = append(why, "verdict="+p.Verdict+"（无 finding 明细——证据缺失本身即缺口）")
		}
		it.Reason = strings.Join(why, "；")
		items = append(items, it)
		failNotes = append(failNotes, p.Route+"("+p.Verdict+")")
	}
	res.Items = len(items)
	res.ItemsOut = items
	if res.Fail+res.Missing == 0 {
		res.Decision = "all-compliant"
	}
	summary := fmt.Sprintf("审计 %d 页：合规 %d / 不满足 %d / 证据缺失 %d；%s",
		res.Pages, res.OK, res.Fail, res.Missing, decisionSummary(res.Decision, failNotes))

	planName := deps.Out.PlanNameOr(in.PlanName, in.Run, reportName)
	workflow := strings.TrimSpace(in.Workflow)
	if workflow == "" {
		workflow = "daily-page-audit"
	}
	if deps.Out != nil && !deps.Out.PlanWriteFace() {
		// #274 声明面：plan.write=false——只回 decision 词不落 WorkflowPlan（文档面
		// 留痕由声明关断；decision 词照常驱动分叉边，不报错）。
		res.Plan = ""
		logf("page-audit triage 汇总 %s（plan 声明不入库，decision=%q）", reportName, res.Decision)
		return res, nil
	}
	plan := renderTriagePlan(planName, workflow, in.Run, reportName, res.Decision, summary, items)
	if err := deps.Apply.Apply(ctx, schemelib.KindWorkflowPlan, planName, []byte(plan)); err != nil {
		return res, fmt.Errorf("page-audit triage: WorkflowPlan/%s 入库失败: %w", planName, err)
	}
	res.Plan = planName
	logf("page-audit triage 汇总 %s → %s（%d 项，decision=%q）", reportName, planName, len(items), res.Decision)
	return res, nil
}

// severityRisk finding 严重度 → 修复风险档（P0=high、P1=medium、P2=low；空/未知=medium）。
func severityRisk(findings []JudgeFinding) string {
	for _, f := range findings {
		switch strings.ToUpper(strings.TrimSpace(f.Severity)) {
		case "P0":
			return "high"
		}
	}
	for _, f := range findings {
		if strings.EqualFold(strings.TrimSpace(f.Severity), "P1") {
			return "medium"
		}
	}
	if len(findings) > 0 {
		return "low"
	}
	return "medium"
}

// decisionSummary 人读结论（全合规=不触发修复；有缺口=列第一屏页面）。
func decisionSummary(decision string, failNotes []string) string {
	if decision == "all-compliant" {
		return "全部页面合规，直达报告，不触发修复流程"
	}
	if len(failNotes) > 5 {
		failNotes = failNotes[:5]
	}
	return "存在不满足项，进入修复流程（" + strings.Join(failNotes, ", ") + "）"
}

// renderTriagePlan WorkflowPlan 实体形态（行内 JSON 计划项——与既有 planDoc 读面同源）。
func renderTriagePlan(name, workflow string, run int64, reportName, decision, summary string, items []TriageItem) string {
	var b strings.Builder
	b.WriteString("apiVersion: core/v1\nkind: WorkflowPlan\nmetadata:\n  name: " + name +
		"\n  scope: global\n  labels: {core/origin: workflow-engine, audit: page-audit}\nspec:\n  workflow: " + workflow +
		"\n  run: " + fmt.Sprint(run) + "\n  node: triage" +
		"\n  decision: " + decision +
		"\n  source: VerifyReport/global/" + reportName +
		"\n  summary: " + fmt.Sprintf("%q", summary) + "\n  items:\n")
	if len(items) == 0 {
		b.WriteString("    []\n")
		return b.String()
	}
	for _, it := range items {
		row, _ := json.Marshal(it)
		b.WriteString("    - " + string(row) + "\n")
	}
	return b.String()
}
