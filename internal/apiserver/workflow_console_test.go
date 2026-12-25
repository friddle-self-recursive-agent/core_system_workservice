package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestWorkflowConsole(t *testing.T) {
	for _, driver := range []string{"sqlite", "memory"} {
		t.Run(driver, func(t *testing.T) {
			store, err := runtimestore.Open(driver, filepath.Join(t.TempDir(), "runs.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			for _, row := range []runtimestore.RunRow{
				{Run: 1, Workflow: "old", Status: "failed"},
				{Run: 2, Workflow: "blocked", Status: "suspended"},
				{Run: 3, Workflow: "registered", Status: "converged", SpecJSON: `{"someEvidence":"retained"}`},
				{Run: 4, Workflow: "old", Status: "converged"},
				{Run: 5, Workflow: "blocked", Status: "converged"},
				{Run: 6, Workflow: "changed", Status: "converged"},
			} {
				if err := store.AppendRun(row); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.AppendServiceSpawn(runtimestore.ServiceSpawnRow{Seq: 1, Run: 1, Workflow: "old"}); err != nil {
				t.Fatal(err)
			}
			if err := store.AppendAgentCLISpawn(runtimestore.AgentCLISpawnRow{Seq: 2, Run: 4, Workflow: "old"}); err != nil {
				t.Fatal(err)
			}
			rl := workflow.NewRunLog(&workflow.RunOptions{Store: store, RingSize: 2})
			sch := testSchemeRaw(t, wfFaceFixture)
			repo := &fakeObjSrc{objs: []*repository.Object{{Kind: "Workflow", Scope: "global", Name: "registered", ResourceVersion: 7, Content: []byte(wfObjectYaml("registered", "global", nil, []string{"Idle"}, ""))}}}
			d := &deps{sch: sch, objects: repo, runs: rl, applier: fakeWriteApplier{}, o: &options{runStore: store, perm: fixturePerm(t)}}
			mux := http.NewServeMux()
			registerWorkflowHistory(d, mux)
			mux.HandleFunc("POST /v1/workflows/{name}/display", d.saveWorkflowDisplay)
			ts := httptest.NewServer(mux)
			defer ts.Close()
			const path = "/v1/workflows/runs/cleanup"
			res, err := http.Get(ts.URL + path)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			var data struct {
				History map[string]*historySummary `json:"history"`
			}
			if err := json.NewDecoder(res.Body).Decode(&data); err != nil {
				t.Fatal(err)
			}
			rows := data.History
			if len(rows) != 4 || rows["old"].Count != 2 || rows["blocked"].Unfinished != 1 || !rows["registered"].Registered {
				t.Fatalf("bad preview: %+v", data)
			}
			const body = `{"targets":[{"name":"old","count":2,"lastRun":4},{"name":"blocked","count":2,"lastRun":5},{"name":"registered","count":1,"lastRun":3},{"name":"changed","count":1,"lastRun":5}]}`
			if code, _ := rcPost(t, ts, path, body, ""); code != 403 {
				t.Fatalf("unauthorized cleanup %d", code)
			}
			if code, _ := rcPost(t, ts, path, `{"targets":[]}`, adminSubject); code != 400 {
				t.Fatalf("empty request %d", code)
			}
			code, payload := rcPost(t, ts, path, body, adminSubject)
			if code != 200 {
				t.Fatalf("cleanup %d %v", code, payload)
			}
			results := payload["results"].([]any)
			if len(results) != 4 || results[0].(map[string]any)["purged"] != float64(2) || results[0].(map[string]any)["spawns"] != float64(2) {
				t.Fatal(results)
			}
			for _, row := range results[1:] {
				if row.(map[string]any)["error"] == nil {
					t.Fatal(results)
				}
			}
			if _, err := rl.PurgeWorkflowHistory("blocked", 0); err != runtimestore.ErrHistoryInFlight {
				t.Fatalf("outside ring %v", err)
			}
			if err := store.AppendRun(runtimestore.RunRow{Run: 1, Workflow: "old", Status: "done"}); err != nil {
				t.Fatal(err)
			}
			after, err := d.workflowHistory(context.Background())
			if err != nil || len(after) != 3 || after["old"] != nil || after["blocked"].Count != 2 {
				t.Fatalf("after: %v %v", after, err)
			}
			const display = "/v1/workflows/registered/display"
			const text = `{"scope":"global","title":"New title","description":"About","revision":0}`
			if code, _ := rcPost(t, ts, display, text, ""); code != 403 {
				t.Fatalf("unauthorized edit %d", code)
			}
			if code, body := rcPost(t, ts, display, text, adminSubject); code != 200 {
				t.Fatalf("display edit %d %v", code, body)
			}
			if code, _ := rcPost(t, ts, display, text, adminSubject); code != 409 {
				t.Fatalf("stale overwrite %d", code)
			}
			listing := buildWorkflowsPayload(context.Background(), sch, repo, rl, nil, nil, nil, store.(runtimestore.DisplayStore))
			found := false
			for _, r := range listing["workflows"].([]map[string]any) {
				if r["name"] == "registered" {
					found = r["title"] == "New title" && r["description"] == "About" && r["primaryRv"] == int64(7)
				}
			}
			if !found {
				t.Fatal("display metadata missing or execution revision changed")
			}
			app := httptest.NewServer(New(sch, repo, fakeWriteApplier{}, nil, fakeTriggers{}, rl, nil, nil, nil, WithRunRecordStore(store), WithPerm(fixturePerm(t))))
			defer app.Close()
			for _, id := range []string{"3", "6"} {
				url := "/v1/workflows/runs/" + id + "/title"
				if code, body := rcPost(t, app, url, `{"title":"Revised","description":"Details"}`, adminSubject); code != 200 {
					t.Fatalf("edit run %d %v", code, body)
				}
				if code, _ := rcPost(t, app, url, `{"title":"Revised again"}`, adminSubject); code != 200 {
					t.Fatal(code)
				}
			}
			for _, id := range []int64{3, 6} {
				records, err := store.ListRunsQuery(runtimestore.RunQuery{Run: id})
				if err != nil || len(records) != 1 {
					t.Fatal(records, err)
				}
				rec := workflow.RunRecordFromRow(records[0])
				if rec.Title != "Revised again" || rec.Description != "Details" || rec.TitleSource != "manual" {
					t.Fatal("metadata roundtrip", rec.Title, rec.Description, rec.TitleSource)
				}
				if id == 3 {
					var fields map[string]any
					if json.Unmarshal([]byte(records[0].SpecJSON), &fields) != nil || fields["someEvidence"] != "retained" {
						t.Fatal("lost original evidence")
					}
				}
			}
		})
	}
}
