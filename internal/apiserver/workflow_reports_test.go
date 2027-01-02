package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/report"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestWorkflowReports(t *testing.T) {
	sch, err := scheme.Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Report, storage: global/reports/<name>.yaml}
`))
	if err != nil {
		t.Fatal(err)
	}
	store, err := runtimestore.Open("sqlite", filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	for _, r := range []runtimestore.RunRow{
		{Run: 11, Workflow: "review", Status: "converged", Involved: "Task/shop/work"},
		{Run: 12, Workflow: "check", Status: "failed", Involved: "Task/shop/other"},
		{Run: 13, Workflow: "private", Status: "converged", Involved: "Task/other/task"},
	} {
		if err := store.AppendRun(r); err != nil {
			t.Fatal(err)
		}
	}
	src := &ctxFakeSrc{}
	for name, body := range map[string]string{
		"early":   "type: BugReport, run: 11, createdAt: '2025-08-31T16:00:00Z'",
		"later":   "type: StatusReport, run: 11, createdAt: '2025-09-01T15:59:59.999Z'",
		"next":    "type: BugReport, run: 12, createdAt: '2025-09-01T16:00:00Z'",
		"failed":  "type: BugReport, run: 12, createdAt: '2025-09-01T15:58:00Z'",
		"foreign": "type: BugReport, run: 13, createdAt: '2025-09-01T15:59:59Z'",
		"unbound": "type: BugReport, createdAt: '2025-09-01T15:59:59Z'",
	} {
		src.objs = append(src.objs, &repository.Object{Kind: "Report", Name: name, Scope: "global", Content: []byte("spec: {summary: " + name + ", system: shop, evidence: [hidden], " + body + "}")})
	}
	src.objs = append(src.objs, &repository.Object{Kind: "Report", Name: "other", Scope: "global", Content: []byte("spec: {type: BugReport, summary: private, run: 11, system: other}")})
	snapshot := report.Spec{Type: report.TypeDaily, Source: "Workflow/global/review", System: "shop", Target: report.DailyRule, Alias: "Daily progress",
		Revision: "2025-08-31", Stage: "snapshot", Outcome: "partial", CreatedAt: "2025-09-01T16:01:00Z",
		Evidence: []string{report.DailyRule + "@1", "review"}, Summary: report.DailyBody{Window: "previous day", Workflow: "executed",
			Development: "pending", Added: "1", Resolved: "0", Reopened: "0", Open: "1", Acceptance: "pending", Evidence: "review"}.Summary()}
	src.objs = append(src.objs, report.Body("global", report.NameOf(snapshot), snapshot))
	app := New(sch, src, nil, nil, nil, workflow.NewRunLog(nil), nil, nil, nil, WithRunRecordStore(store))
	v := &consoleVisibility{read: func(path string) bool { return path == "systems/shop" }}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		app.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), visibilityKey{}, v)))
	}))
	t.Cleanup(ts.Close)
	const path = "/v1/work-reports?view=workflow"
	const day = path + "&from=2025-08-31T16:00:00Z&until=2025-09-01T16:00:00Z"
	code, daily := get(t, ts, day)
	if code != 200 || daily["total"] != float64(3) || daily["bugs"] != float64(2) || daily["partial"] != false || daily["items"].([]any)[0].(map[string]any)["status"] != "failed" {
		t.Fatal(code, daily)
	}
	_, tomorrow := get(t, ts, path+"&from=2025-09-01T16:00:00Z&until=2025-09-02T16:00:00Z")
	first := tomorrow["items"].([]any)[0].(map[string]any)
	if tomorrow["total"] != float64(2) || first["category"] != "daily" || first["run"] != float64(0) || first["stage"] != "snapshot" || first["workflow"] != "review" {
		t.Fatal(tomorrow)
	}
	_, filtered := get(t, ts, day+"&workflow=review")
	if filtered["total"] != float64(2) || len(filtered["groups"].(map[string]any)) != 2 {
		t.Fatal(filtered)
	}
	const exact = path + "&run=11&limit=1"
	_, run := get(t, ts, exact)
	row := run["items"].([]any)[0].(map[string]any)
	if run["total"] != float64(2) || row["name"] != "early" || row["evidence"] != nil || row["workflow"] != "review" {
		t.Fatal(run)
	}
	cursor := url.QueryEscape(run["nextCursor"].(string))
	_, last := get(t, ts, exact+"&cursor="+cursor)
	if last["items"].([]any)[0].(map[string]any)["name"] != "later" || last["hasMore"] != false {
		t.Fatal(last)
	}
	for _, bad := range []string{path, path + "&run=0", day + "&run=11", strings.Replace(day, "09-01", "09-02", 1), day + "&cursor=" + cursor} {
		if code, _ := get(t, ts, bad); code != 400 {
			t.Fatal(code, bad)
		}
	}
}

func TestStandaloneStageReport(t *testing.T) {
	sch, err := scheme.Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Report, storage: global/reports/<name>.yaml}
`))
	if err != nil {
		t.Fatal(err)
	}
	repo, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	emit := StandaloneRunReporter(repo)
	run := workflow.RunRecord{Run: 14, Workflow: "demo", WorkflowScope: "global", Involved: "Task/shop/private-text", Status: workflow.RunSuspended}
	emit(run)
	run.Status = workflow.RunConverged
	emit(run)
	emit(run)
	run.Run = 15
	run.Status = workflow.RunFailed
	emit(run)
	run.Run = 16
	run.Involved = "ChangePlan/shop/sample"
	emit(run)
	rows, err := repo.List(report.WithWriteAccess(t.Context()), report.Kind, "global")
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows %d %v", len(rows), err)
	}
	for _, row := range rows {
		s, ok := report.Parse(row.Content)
		if !ok || s.Type != report.TypeStage || s.System != "shop" || s.Verdict != "" || strings.Contains(string(row.Content), "private-text") ||
			map[int64]string{14: workflow.RunConverged, 15: workflow.RunFailed}[s.Run] != s.Outcome {
			t.Fatal(s)
		}
	}
}
