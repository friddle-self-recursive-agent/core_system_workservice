// output_test.go —— verify 输出声明投影回归（issue #274：写闸/命名单点优先级/词表闭合）。
package pageaudit

import (
	"context"
	"strings"
	"testing"
)

func boolPtr(b bool) *bool { return &b }

func TestOutputDeclsDefaultsZeroFlip(t *testing.T) {
	var nilOut *OutputDecls
	if !nilOut.ReportWriteFace() || !nilOut.PlanWriteFace() {
		t.Fatal("nil 声明=缺省=双面照写（零翻转）")
	}
	if n := nilOut.ReportNameOr("", 42); n != "verify-report-run42" {
		t.Fatalf("缺省报告名不符：%q", n)
	}
	if n := nilOut.PlanNameOr("", 42, "verify-report-run42"); n != "plan-run42" {
		t.Fatalf("缺省计划名不符：%q", n)
	}
	// params 显式名压过一切（params > scheme 声明 > 缺省）。
	declared := &OutputDecls{ReportName: "declared-report", PlanName: "declared-plan"}
	if n := declared.ReportNameOr("explicit", 1); n != "explicit" {
		t.Fatalf("params 显式名应优先：%q", n)
	}
	if n := declared.ReportNameOr("", 1); n != "declared-report" {
		t.Fatalf("scheme 声明名应压过缺省：%q", n)
	}
	if n := declared.PlanNameOr("", 0, "rr"); n != "declared-plan" {
		t.Fatalf("scheme 声明计划名应压过缺省：%q", n)
	}
	if n := nilOut.PlanNameOr("", 0, "rr"); n != "plan-rr" {
		t.Fatalf("无 run 无声明应回退报告名锚：%q", n)
	}
}

func TestTriagePlanWriteFalseSkipsApply(t *testing.T) {
	ap := &fakeApplier{}
	out := &OutputDecls{PlanWrite: boolPtr(false), PlanName: "triage-plan-42"}
	res, err := Triage(context.Background(), TriageInput{Run: 42, Workflow: "daily-page-audit"},
		Deps{Get: fakeGetter{raw: []byte(triageReportFail)}, Apply: ap, Out: out})
	if err != nil {
		t.Fatal(err)
	}
	if ap.kind != "" {
		t.Fatalf("plan.write=false 不应落库，却落了 %s/%s", ap.kind, ap.name)
	}
	if res.Plan != "" {
		t.Fatalf("声明不落库时 Plan 应为空：%q", res.Plan)
	}
	if res.Decision != "" || res.Items != 1 {
		t.Fatalf("decision 词与修复项不受写闸影响: %+v", res)
	}
}

func TestTriageDeclaredNamesAndVerdicts(t *testing.T) {
	ap := &fakeApplier{}
	out := &OutputDecls{
		PlanName: "custom-plan-42",
		Verdicts: []string{"ok", "fail"}, // 闭合词表不含 evidence_missing
	}
	raw := strings.Replace(triageReportFail, "verdict: fail", "verdict: evidence_missing", 1)
	res, err := Triage(context.Background(), TriageInput{Run: 42}, Deps{Get: fakeGetter{raw: []byte(raw)}, Apply: ap, Out: out})
	if err != nil {
		t.Fatal(err)
	}
	if ap.name != "custom-plan-42" {
		t.Fatalf("声明计划名未生效：%q", ap.name)
	}
	if res.Missing != 1 || res.Fail != 0 {
		t.Fatalf("词表外词应按证据缺失口径归类: %+v", res)
	}
}

func TestTriagePlanWriteTrueStillApplies(t *testing.T) {
	ap := &fakeApplier{}
	out := &OutputDecls{PlanWrite: boolPtr(true)}
	if _, err := Triage(context.Background(), TriageInput{Run: 42},
		Deps{Get: fakeGetter{raw: []byte(triageReportAllOK)}, Apply: ap, Out: out}); err != nil {
		t.Fatal(err)
	}
	if ap.kind != "WorkflowPlan" || ap.name != "plan-run42" {
		t.Fatalf("显式 write=true 应照常落库：%s/%s", ap.kind, ap.name)
	}
}

func TestTriagePlanWriteFalseNilApplyOK(t *testing.T) {
	// 声明不落库时写面缺席不再是错误（此前 Apply nil=显式失败——写闸关断后放行）。
	res, err := Triage(context.Background(), TriageInput{Run: 44},
		Deps{Get: fakeGetter{raw: []byte(triageReportAllOK)}, Out: &OutputDecls{PlanWrite: boolPtr(false)}})
	if err != nil {
		t.Fatalf("plan.write=false 时写面缺席应放行: %v", err)
	}
	if res.Decision != "all-compliant" {
		t.Fatalf("decision 词应照常产出：%q", res.Decision)
	}
}
