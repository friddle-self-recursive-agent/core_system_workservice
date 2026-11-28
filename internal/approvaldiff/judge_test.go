package approvaldiff

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestApprovalJudgeDocName(t *testing.T) {
	if got := approvalJudgeDocName(112); got != "inneragent-approval-run112" {
		t.Fatalf("自审批判决文档名不符: %s", got)
	}
	if approvalJudgeDocName(1) == approvalJudgeDocName(2) {
		t.Fatal("不同 run 判决文档名不得碰撞")
	}
}

func TestParseVerdictJSON(t *testing.T) {
	cases := []struct {
		raw       string
		granted   bool
		risk      string
		wantError bool
	}{
		{`{"granted":true,"risk":"low","reason":"测试全绿"}`, true, "low", false},
		{"```json\n{\"granted\":false,\"risk\":\"high\",\"reason\":\"删库\"}\n```", false, "high", false},
		{`{"granted":true,"risk":"???","reason":"x"}`, true, "high", false}, // 词形非法=失败收敛
		{`{"granted":true,"reason":"缺 risk"}`, true, "high", false},
		{`前后散文`, false, "", true},
	}
	for _, c := range cases {
		v, err := parseVerdictJSON(c.raw)
		if (err != nil) != c.wantError {
			t.Errorf("parseVerdictJSON(%q) err=%v wantError=%v", c.raw, err, c.wantError)
			continue
		}
		if err == nil && (v.Granted != c.granted || v.Risk != c.risk) {
			t.Errorf("parseVerdictJSON(%q) = %+v", c.raw, v)
		}
	}
}

func TestParseVerdictDocIdempotentRead(t *testing.T) {
	v := workflow.ApprovalVerdict{Granted: false, Risk: "medium", Reason: "涉及权限"}
	doc := approvalVerdictDoc(workflow.RunRecord{Run: 42}, "Workflow/global/x", approvalJudgeDocName(42),
		workflow.ApprovalPolicy{AutoCriteria: "准则", MaxRiskLevel: "low"}, "escalate", v, "标题: 探针\n正文:\n内容")
	got, ok := parseVerdictDoc(doc)
	if !ok || got.Granted || got.Risk != "medium" || !strings.Contains(got.Reason, "涉及权限") {
		t.Fatalf("幂等回读不符: ok=%v v=%+v\ndoc=%s", ok, got, doc)
	}
	if !strings.Contains(doc, "subject: |") || !strings.Contains(doc, "标题: 探针") {
		t.Fatalf("判决文档应带被审物 subject 块（人审兜底信息面——2026-11-28 用户裁定）:\n%s", doc)
	}
}

func TestGhIssueSubjectAndReadSubject(t *testing.T) {
	// repo#n 词形解析：非法词形返回空串走 readBase/占位（真实拉取走网络，单测只验词形分派与占位兜底）。
	g := &Generator{}
	if s := g.ghIssueSubject(context.Background(), "bad-format"); s != "" {
		t.Fatalf("非 name#n 词形应返回空串走 readBase/占位: %q", s)
	}
	// 非对象、非 issue 词形 → 占位词形（不冒充空串——2026-11-28「待批内容为空」缺陷锚）。
	if s := g.readSubject(context.Background(), "NoSuch/none/x"); s == "" {
		t.Fatal("被审物不可读应有显式占位")
	}
}

// TestParseVerdictJSONCriteria 六判据逐项词形解析（R-ENG-10 / workservice #46）：
// 六键归一（全称同义）、非法词形失败收敛为「不确定」、非判据键丢弃。
func TestParseVerdictJSONCriteria(t *testing.T) {
	raw := `{"granted":true,"risk":"low","reason":"六项过","criteria":` +
		`{"完善":"满足","解耦":"不通过","可自动化运行":"满足","可用":"yes",` +
		`"可扩展":"??","以人为本":"满足","界面设计以人为本":"满足","杂项":"满足"}}`
	v, err := parseVerdictJSON(raw)
	if err != nil {
		t.Fatalf("parseVerdictJSON err=%v", err)
	}
	want := map[string]string{
		"完善": "满足", "解耦": "不满足", "可自动化运行": "满足",
		"可用": "满足", "可扩展": "不确定", "以人为本": "满足",
	}
	for k, w := range want {
		if v.Criteria[k] != w {
			t.Errorf("criteria[%q]=%q，期望 %q", k, v.Criteria[k], w)
		}
	}
	if len(v.Criteria) != len(want) {
		t.Fatalf("criteria 键数=%d，期望 %d（非判据键须丢弃）: %v", len(v.Criteria), len(want), v.Criteria)
	}
}

// TestApprovalVerdictDocSixCriteria 判决 DocumentDiff 可见六判据逐项判定 + 权威源引用，
// 且不复制判据释义全文（防双源漂移）。
func TestApprovalVerdictDocSixCriteria(t *testing.T) {
	v := workflow.ApprovalVerdict{Granted: true, Risk: "low", Reason: "全绿", Criteria: map[string]string{
		"完善": "满足", "解耦": "满足", "可自动化运行": "满足", "可用": "满足", "可扩展": "满足", "以人为本": "满足",
	}}
	doc := approvalVerdictDoc(workflow.RunRecord{Run: 46}, "Workflow/global/doc-apply", approvalJudgeDocName(46),
		workflow.ApprovalPolicy{AutoCriteria: "准则", MaxRiskLevel: "low"}, "approve", v, "标题")
	for _, k := range sixCriteriaKeys {
		if !strings.Contains(doc, k+" | ") {
			t.Errorf("判决文档缺六判据逐项判定行 %q:\n%s", k, doc)
		}
	}
	if !strings.Contains(doc, criteriaRuleRef) {
		t.Fatalf("判决文档应引用权威源规则名（不复制全文）:\n%s", doc)
	}
	if strings.Contains(doc, "覆盖该面全场景不缺角") {
		t.Fatal("判决文档复制了 rule_eng 判据全文——双源漂移，应只引用规则名")
	}
	got, ok := parseVerdictDoc(doc)
	if !ok || len(got.Criteria) != len(sixCriteriaKeys) {
		t.Fatalf("六判据幂等回读失败: ok=%v criteria=%v", ok, got.Criteria)
	}
	if got.Criteria["以人为本"] != "满足" {
		t.Fatalf("六判据幂等回读词形错: %v", got.Criteria)
	}
}
