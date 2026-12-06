package scheme

import (
	"testing"
)

// #274 verify 报告输出声明（spec.runtime.verify 段）——缺省零翻转 / 声明覆盖 / 命名词形展开 / 词表闭合。

func TestVerifyOutputDefaults(t *testing.T) {
	var nilSch *Scheme
	c := nilSch.VerifyOutput()
	if !c.ReportWrite || !c.PlanWrite {
		t.Fatalf("缺省必须零翻转（write=true 双面）：report=%v plan=%v", c.ReportWrite, c.PlanWrite)
	}
	if c.ReportNameWord != "verify-report-run{run}" || c.PlanNameWord != "plan-run{run}" {
		t.Fatalf("缺省命名词形不符：report=%q plan=%q", c.ReportNameWord, c.PlanNameWord)
	}
	if c.ReportTemplate != "VerifyReport/global/builtin-verify-report" {
		t.Fatalf("缺省模板引用不符：%q", c.ReportTemplate)
	}
	if c.ExpandReportName(25894) != "verify-report-run25894" || c.ExpandPlanName(25894) != "plan-run25894" {
		t.Fatalf("缺省词形展开不符：report=%q plan=%q", c.ExpandReportName(25894), c.ExpandPlanName(25894))
	}
	// 无 run 号：去占位段保幂等词根（不产出含 {run} 字面的名字）。
	if n := c.ExpandReportName(0); n != "verify-report" {
		t.Fatalf("无 run 号词根回退不符：%q", n)
	}
	for _, v := range []string{"ok", "fail", "evidence_missing", "design_missing"} {
		if !c.VerdictKnown(v) {
			t.Fatalf("缺省词表缺 %q", v)
		}
	}
	if c.VerdictKnown("pass") {
		t.Fatalf("表外词 pass 不该算已知")
	}
}

func TestVerifyOutputDeclared(t *testing.T) {
	s := &Scheme{Spec: SpecBody{Runtime: map[string]any{
		"verify": map[string]any{
			"report": map[string]any{"write": false, "name": "audit-{run}", "template": ""},
			"plan":   map[string]any{"write": false, "name": "triage-plan-{run}"},
			"verdicts": []any{"ok", "fail"},
		},
	}}}
	c := s.VerifyOutput()
	if c.ReportWrite || c.PlanWrite {
		t.Fatalf("声明 write=false 未生效：report=%v plan=%v", c.ReportWrite, c.PlanWrite)
	}
	if c.ExpandReportName(7) != "audit-7" || c.ExpandPlanName(7) != "triage-plan-7" {
		t.Fatalf("声明词形展开不符：report=%q plan=%q", c.ExpandReportName(7), c.ExpandPlanName(7))
	}
	if c.ReportTemplate != "" {
		t.Fatalf("显式空模板应保留（不写 template 字段）：%q", c.ReportTemplate)
	}
	if c.VerdictKnown("evidence_missing") {
		t.Fatalf("声明词表闭合失效：evidence_missing 不在声明的 [ok fail] 内")
	}
	if !c.VerdictKnown("ok") || !c.VerdictKnown("fail") {
		t.Fatalf("声明词表词丢失")
	}
}

func TestVerifyOutputPartialDeclaredKeepsDefaults(t *testing.T) {
	// 部分声明：只声明 report.write=false，其余键回缺省（缺键=不发明）。
	s := &Scheme{Spec: SpecBody{Runtime: map[string]any{
		"verify": map[string]any{"report": map[string]any{"write": false}},
	}}}
	c := s.VerifyOutput()
	if c.ReportWrite {
		t.Fatalf("report.write=false 未生效")
	}
	if !c.PlanWrite || c.PlanNameWord != "plan-run{run}" || c.ReportNameWord != "verify-report-run{run}" {
		t.Fatalf("未声明键应回缺省：plan=%v planName=%q reportName=%q", c.PlanWrite, c.PlanNameWord, c.ReportNameWord)
	}
	if len(c.Verdicts) != 4 {
		t.Fatalf("词表未声明应回缺省 4 词：%v", c.Verdicts)
	}
	// 脏词形（空串名/全空 verdicts）不覆盖缺省。
	s.Spec.Runtime["verify"] = map[string]any{
		"report": map[string]any{"name": "  "}, "verdicts": []any{"", "  "},
	}
	c = s.VerifyOutput()
	if c.ReportNameWord != "verify-report-run{run}" || len(c.Verdicts) != 4 {
		t.Fatalf("脏词形应回缺省：name=%q verdicts=%v", c.ReportNameWord, c.Verdicts)
	}
}
