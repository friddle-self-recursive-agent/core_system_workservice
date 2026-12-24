package apiserver

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func workTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	sch, err := scheme.Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Proposal, storage: global/proposals/<name>.yaml}
  docTypes:
    - {name: DesignDoc, category: design}
    - {name: BugDoc, category: runtime}
    - {name: DocumentDiff, category: runtime}
    - {name: VerifyReport, category: runtime}
    - {name: SessionLog, category: runtime}
`))
	if err != nil {
		t.Fatal(err)
	}
	store, err := runtimestore.Open("sqlite", filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	spec, _ := json.Marshal(map[string]string{"workflowScope": "global", "llmSnapshots": "private-snapshot",
		"relations":     `{"commits":[{"sha":"abcd","message":"check totals"}]}`,
		"nodeArtifacts": `[{"kind":"DocumentDiff","scope":"global","name":"order"}]`})
	for _, row := range []runtimestore.RunRow{
		{Run: 1, Workflow: "ship", Type: "Z", Status: "converged", Involved: "ServiceDesc/global/shop", SpecJSON: string(spec),
			VerifyJSON: `{"ok":true,"passChecks":1,"findings":[{"severity":"pass","rule":"totals"}]}`, Title: "Order update"},
		{Run: 2, Workflow: "ship", Type: "A", TriggerSeq: 10, Status: "converged", Involved: "Task/shop/b", VerifyJSON: `{"ok":true}`},
		{Run: 3, Workflow: "ship", Type: "A", TriggerSeq: 11, Status: "failed", Involved: "Workflow/old-shop/ship", VerifyJSON: `{"ok":true,"passChecks":1,"unbound":1}`},
		{Run: 4, Workflow: "ship", Type: "Z", Status: "running", Involved: "Task/shop/d"},
		{Run: 5, Workflow: "ship", Type: "A", Status: "converged", SpecJSON: `{"workflowScope":"other"}`},
	} {
		if err := store.AppendRun(row); err != nil {
			t.Fatal(err)
		}
	}
	src := &ctxFakeSrc{objs: []*repository.Object{
		{Kind: "ServiceDesc", Scope: "shop", Name: "shop", Content: []byte("spec: {workflowScope: old-shop, serviceGroup: retail}")},
		{Kind: "DocumentDiff", Scope: "global", Name: "order", Content: []byte("metadata: {tags: [topic:order]}\nspec: {target: ServiceDesc/global/shop}")},
		{Kind: "BugDoc", Scope: "shop", Name: "retry", Content: []byte("spec: {title: retry}")},
		{Kind: "VerifyReport", Scope: "global", Name: "receipt", Content: []byte("spec: {run: 1, summary: {pages: 3, ok: 2, fail: 1}}")},
		{Kind: "BugDoc", Scope: "other", Name: "retry"},
		{Kind: "DesignDoc", Scope: "shop", Name: "goals"},
		{Kind: "SessionLog", Scope: "shop", Name: "private"},
		{Kind: "Proposal", Scope: "global", Name: "run", Content: []byte("metadata: {labels: {core/trigger-run: '1'}, tags: [topic:order]}\nspec: {title: change, system: shop, category: feature, status: approved}")},
		{Kind: "Proposal", Scope: "shop", Name: "chat", Content: []byte("spec: {title: update, status: landed}")},
		{Kind: "Proposal", Scope: "other", Name: "manual", Content: []byte("spec: {title: manual, origin: console, status: submitted}")},
		{Kind: "Proposal", Scope: "other", Name: "unknown", Content: []byte("spec: {title: archive}")},
	}}
	log, err := opslog.OpenSQLite(filepath.Join(t.TempDir(), "log.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	for _, l := range []opslog.ApplyLog{
		{Obj: "Proposal/shop/chat", Result: "ok", ResourceVersion: 1, FieldManager: "console:propose:chat:confirm", ReasonRef: "intake:abc-intake:v1"},
		{Obj: "Proposal/shop/chat", Result: "ok", ResourceVersion: 2, FieldManager: "console:approve", ReasonRef: "approve"},
		{Obj: "Proposal/other/unknown", Result: "denied", ResourceVersion: 1, FieldManager: "console:proposal", ReasonRef: "manual"},
	} {
		if err := log.AppendApply(l); err != nil {
			t.Fatal(err)
		}
	}
	server := httptest.NewServer(New(sch, src, nil, nil, nil, workflow.NewRunLog(nil), nil, nil, nil, WithRunRecordStore(store), WithApplyLog(log)))
	t.Cleanup(server.Close)
	return server
}

func TestWorkReportsEvidenceAndPaging(t *testing.T) {
	ts := workTestServer(t)
	const path = "/v1/work-reports?system=shop"
	code, all := get(t, ts, path)
	if code != 200 || all["total"] != float64(6) {
		t.Fatalf("terminal runs and evidence only: %v", all)
	}
	counts := all["totals"].(map[string]any)
	for key, n := range map[string]int{"run": 3, "success": 2, "verified": 1, "diff": 1, "bug": 1, "development": 1, "verification": 1} {
		if counts[key] != float64(n) {
			t.Fatalf("%s: %v", key, all)
		}
	}
	raw, _ := json.Marshal(all)
	if strings.Contains(string(raw), "private") || !strings.Contains(string(raw), "totals") || !strings.Contains(string(raw), "check totals") {
		t.Fatalf("projection %s", raw)
	}
	const filter = path + "&scope=global&tag=topic%3Aorder&limit=1"
	_, first := get(t, ts, filter)
	if first["total"] != float64(2) || first["items"].([]any)[0].(map[string]any)["title"] != "Order update" {
		t.Fatal(first)
	}
	token := url.QueryEscape(first["nextCursor"].(string))
	_, next := get(t, ts, filter+"&cursor="+token)
	if next["items"].([]any)[0].(map[string]any)["kind"] != "DocumentDiff" || next["hasMore"] != false {
		t.Fatal(next)
	}
	if status, _ := get(t, ts, path+"&cursor="+token); status != 400 {
		t.Fatal(status)
	}
	_, pass := get(t, ts, path+"&result=verified")
	if pass["total"] != float64(1) || pass["items"].([]any)[0].(map[string]any)["run"] != float64(1) {
		t.Fatal(pass)
	}
}

func TestWorkspaceEventOrderBeforePaging(t *testing.T) {
	ts := workTestServer(t)
	const path = "/v1/workflows/runs?view=workspace&scope=global&system=shop&sort=event&limit=2"
	for i, extra := range []string{"", "&page=2"} {
		status, page := get(t, ts, path+extra)
		if status != 200 || page["total"] != float64(4) || page["pages"] != float64(2) {
			t.Fatal(status, page)
		}
		for j, item := range page["runs"].([]any) {
			row := item.(map[string]any)
			if row["run"] != []float64{3, 2, 4, 1}[i*2+j] || row["system"] != "shop" || row["scope"] != "global" {
				t.Fatal(row)
			}
		}
	}
	_, one := get(t, ts, path+"&run=1")
	if one["total"] != float64(1) || one["runs"].([]any)[0].(map[string]any)["title"] != "Order update" {
		t.Fatal(one)
	}
}

func TestProposalOriginOnListAndDetail(t *testing.T) {
	ts := workTestServer(t)
	for name, source := range map[string]string{"run": "workflow", "chat": "chat", "manual": "manual", "unknown": "unknown"} {
		path := "/v1/proposals?limit=1&source=" + source
		if name == "run" {
			path += "&scope=global&system=shop&tag=topic%3Aorder&category=feature"
		}
		code, page := get(t, ts, path)
		if code != 200 || page["total"] != float64(1) {
			t.Fatal(code, page)
		}
		row := page["items"].([]any)[0].(map[string]any)
		_, detail := get(t, ts, "/v1/proposals/"+name+"?scope="+row["scope"].(string))
		if row["name"] != name || detail["source"] != source || row["system"] != detail["system"] {
			t.Fatal(row, detail)
		}
		if name == "run" && detail["sourceRun"] != float64(1) || name == "chat" && detail["sourceSession"] != "abc" {
			t.Fatal(detail)
		}
	}
}
