// triage_test.go —— 审计汇总动作（page-audit/triage）与路由并集回归。
package pageaudit

import (
	"context"
	"strings"
	"testing"
)

type fakeGetter struct {
	raw []byte
	err error
}

func (f fakeGetter) Read(context.Context, string, string, string) ([]byte, error) {
	return f.raw, f.err
}

type fakeApplier struct {
	kind, name string
	body       []byte
}

func (f *fakeApplier) Apply(_ context.Context, kind, name string, content []byte) error {
	f.kind, f.name, f.body = kind, name, content
	return nil
}

const triageReportFail = `apiVersion: core/v1
kind: VerifyReport
metadata: {name: verify-report-run42, scope: global}
spec:
  run: 42
  target: "http://127.0.0.1:36711/"
  pages:
    - route: "#/welcome"
      verdict: ok
    - route: "#/approvals"
      verdict: fail
      findings:
        - dimension: 交互闭环
          severity: P1
          what: 点击「批准」无结果态
          evidence: "截图 /tmp/audit/02-approvals.png (120,340)"
          designRef: rule/rule_ux.md#R-UX-4
          acceptance: 批准后出成功回执且列表刷新
  summary: {pages: 2, ok: 1, fail: 1, p0: 0, p1: 1, p2: 0}
`

const triageReportAllOK = `apiVersion: core/v1
kind: VerifyReport
metadata: {name: verify-report-run43, scope: global}
spec:
  pages:
    - route: "#/welcome"
      verdict: ok
    - route: "#/approvals"
      verdict: ok
  summary: {pages: 2, ok: 2, fail: 0, p0: 0, p1: 0, p2: 0}
`

func TestTriageFailProducesPlanAndAdvance(t *testing.T) {
	ap := &fakeApplier{}
	res, err := Triage(context.Background(), TriageInput{Run: 42, Workflow: "daily-page-audit"},
		Deps{Get: fakeGetter{raw: []byte(triageReportFail)}, Apply: ap})
	if err != nil {
		t.Fatal(err)
	}
	if res.Decision != "" {
		t.Fatalf("有 fail 时 decision 应为空（机械 advance 进修复），得 %q", res.Decision)
	}
	if res.Pages != 2 || res.OK != 1 || res.Fail != 1 || res.Missing != 0 {
		t.Fatalf("计数不对: %+v", res)
	}
	if res.Items != 1 || len(res.ItemsOut) != 1 {
		t.Fatalf("应产出 1 个修复项，得 %d", res.Items)
	}
	it := res.ItemsOut[0]
	if it.Key != "#/approvals" || it.Action != "fix" || it.Risk != "medium" || it.Surface != "ui" {
		t.Fatalf("计划项词形不对: %+v", it)
	}
	if !strings.Contains(it.Reason, "证据：") || !strings.Contains(it.Reason, "验收：") {
		t.Fatalf("理由缺证据/验收: %q", it.Reason)
	}
	if ap.kind != "WorkflowPlan" || ap.name != "audit-plan-run42" {
		t.Fatalf("落库词形不对: %s/%s", ap.kind, ap.name)
	}
	for _, want := range []string{"kind: WorkflowPlan", "  decision: \n", "  items:", "\"key\":\"#/approvals\""} {
		if !strings.Contains(string(ap.body), want) {
			t.Errorf("计划实体缺 %q:\n%s", want, ap.body)
		}
	}
}

func TestTriageAllCompliantSkipsFix(t *testing.T) {
	ap := &fakeApplier{}
	res, err := Triage(context.Background(), TriageInput{Run: 43}, Deps{Get: fakeGetter{raw: []byte(triageReportAllOK)}, Apply: ap})
	if err != nil {
		t.Fatal(err)
	}
	if res.Decision != "all-compliant" {
		t.Fatalf("全合规 decision 应为 all-compliant，得 %q", res.Decision)
	}
	if res.Items != 0 || len(res.ItemsOut) != 0 {
		t.Fatalf("全合规不应产出修复项，得 %d", res.Items)
	}
	if !strings.Contains(string(ap.body), "decision: all-compliant") {
		t.Fatalf("计划实体缺 all-compliant 决策词:\n%s", ap.body)
	}
}

func TestTriageMissingReportFailsExplicitly(t *testing.T) {
	_, err := Triage(context.Background(), TriageInput{Run: 99},
		Deps{Get: fakeGetter{err: context.DeadlineExceeded}, Apply: &fakeApplier{}})
	if err == nil {
		t.Fatal("报告读不到应显式失败，不能当全合规")
	}
	if !strings.Contains(err.Error(), "读 VerifyReport") {
		t.Fatalf("错误词形不含读报告缺口: %v", err)
	}
}

func TestTriageEmptyPagesFails(t *testing.T) {
	raw := []byte("apiVersion: core/v1\nkind: VerifyReport\nmetadata: {name: x, scope: global}\nspec:\n  pages: []\n")
	_, err := Triage(context.Background(), TriageInput{Run: 1}, Deps{Get: fakeGetter{raw: raw}, Apply: &fakeApplier{}})
	if err == nil {
		t.Fatal("无 pages 应显式失败")
	}
}

func TestMergeRoutesDeclaredFirstAndDedup(t *testing.T) {
	got := mergeRoutes([]string{"#/welcome", "#/chatlist"}, []string{"#/chatlist", "#/tasks", "#/events"}, 3)
	want := []string{"#/welcome", "#/chatlist", "#/tasks"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("并集/保序/截断不对: got=%v want=%v", got, want)
	}
}

func TestCountPageNavigationFailureKeepsPagesInSync(t *testing.T) {
	res := &Result{}
	page := ReportPage{Route: "#/x", Verdict: "evidence_missing", Findings: []JudgeFinding{{
		Dimension: "navigation", Severity: "P1", What: "页面打不开", Evidence: "45s 未渲染",
		DesignRef: "rule/rule_ux.md#R-UX-4", Acceptance: "可直达",
	}}}
	countPage(res, page)
	if res.Pages != 1 || res.Missing != 1 || res.P1 != 1 {
		t.Fatalf("导航失败页必须计入 pages/missing/p1（summary=len(pages)），得 %+v", res)
	}
	countPage(res, ReportPage{Route: "#/ok", Verdict: "ok"})
	if res.Pages != 2 || res.OK != 1 {
		t.Fatalf("成功页计数不对: %+v", res)
	}
}
