package approvaldiff

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// TestDiffDocNameForRun 判决文档 per-run 命名（2026-11-28「审批为空」纠偏：幂等域=run）。
func TestDiffDocNameForRun(t *testing.T) {
	cases := []struct {
		kind, name string
		run        int64
		want       string
	}{
		{"Workflow", "gh-issue-trigger", 83, "docdiff-workflow-gh-issue-trigger-run83"},
		{"Provider", "openai-default", 79, "docdiff-provider-openai-default-run79"},
		{"Workflow", "core-system-developer-loop", 0, "docdiff-workflow-core-system-developer-loop-run0"},
	}
	for _, c := range cases {
		if got := diffDocNameForRun(c.kind, c.name, c.run); got != c.want {
			t.Errorf("diffDocNameForRun(%q,%q,%d) = %q, want %q", c.kind, c.name, c.run, got, c.want)
		}
	}
}

// TestDiffDocNameForRunDistinct 同一对象不同 run 各生成一份（旧一对象一名幂等 skip 根因的回归闸）。
func TestDiffDocNameForRunDistinct(t *testing.T) {
	a := diffDocNameForRun("Workflow", "gh-issue-trigger", 82)
	b := diffDocNameForRun("Workflow", "gh-issue-trigger", 83)
	if a == b {
		t.Fatalf("per-run 名碰撞：%q", a)
	}
}

// TestBuildDocSixCriteriaSameTable 人审挂起判决文档也带六判据逐项判定，
// 且与 agent 自批判决文档共用同一张表（"agent 自批与人工批同表"——workservice #46）。
func TestBuildDocSixCriteriaSameTable(t *testing.T) {
	crit := map[string]string{
		"完善": "满足", "解耦": "不满足", "可自动化运行": "满足",
		"可用": "满足", "可扩展": "满足", "以人为本": "满足",
	}
	verdict := "改了三行，需人工确认解耦。\n" +
		"完善 | 满足\n解耦 | 不满足\n可自动化运行 | 满足\n可用 | 满足\n可扩展 | 满足\n以人为本 | 满足\n"
	human := buildDoc(workflow.RunRecord{Run: 46}, "Workflow/global/doc-apply",
		"docdiff-workflow-doc-apply-run46", verdict, "基线", "待批稿")
	agent := approvalVerdictDoc(workflow.RunRecord{Run: 46}, "Workflow/global/doc-apply", approvalJudgeDocName(46),
		workflow.ApprovalPolicy{AutoCriteria: "准则", MaxRiskLevel: "low"}, "approve",
		workflow.ApprovalVerdict{Granted: true, Risk: "low", Criteria: crit}, "标题")
	// 同表判定：两路文档解析出的六判据词形必须一致（不比缩进字面——两文档前缀缩进不同）。
	hg, ag := parseCritRows(human), parseCritRows(agent)
	if len(hg) != len(crit) || len(ag) != len(crit) {
		t.Fatalf("自批/人审判决文档六判据项数不等: human=%v agent=%v", hg, ag)
	}
	for k, w := range crit {
		if hg[k] != w || ag[k] != w {
			t.Fatalf("自批/人审判决文档未共用六判据同表: %q human=%q agent=%q 期望=%q", k, hg[k], ag[k], w)
		}
	}
	if !strings.Contains(human, criteriaRuleRef) || !strings.Contains(agent, criteriaRuleRef) {
		t.Fatalf("判决文档应引用权威源规则名:\n---human---\n%s\n---agent---\n%s", human, agent)
	}
}

// TestBuildDocSixCriteriaPendingFallback 人审判决文本无逐项词形时填「人审待判」占位，不冒充判定。
func TestBuildDocSixCriteriaPendingFallback(t *testing.T) {
	doc := buildDoc(workflow.RunRecord{Run: 47}, "Workflow/global/doc-apply", "docdiff-x-run47",
		"（待批稿缺席）", "", "")
	for _, k := range sixCriteriaKeys {
		if !strings.Contains(doc, k+" | "+critPending) {
			t.Errorf("缺席应诚实落「人审待判」占位，缺 %q:\n%s", k, doc)
		}
	}
}
