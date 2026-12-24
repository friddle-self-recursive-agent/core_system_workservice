package apiserver

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestOneShotReuse(t *testing.T) {
	sch := testSchemeRaw(t, strings.Replace(wfFaceFixture, "  eventTypes:", `    - {kind: ServiceDesc, builtin: true, storage: "systems/<s>/services/<name>.yaml"}
  eventTypes:`, 1))
	sessionpolicy.Register(sch)
	repo, err := repository.NewGit(t.TempDir(), sch, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	on := true
	for _, obj := range []repository.Object{
		{Kind: "Workflow", Scope: "global", Name: "shared-check", Content: []byte(wfObjectYaml("shared-check", "global", &on, rcSpec.Phases, ""))},
		{Kind: "ServiceDesc", Scope: "shop", Name: "shop", Content: []byte("apiVersion: core/v1\nkind: ServiceDesc\nmetadata: {scope: shop, name: shop}\nspec: {serviceGroup: storefront}\n")},
		{Kind: "RuleScheme", Scope: "storefront", Name: sessionpolicy.WorkflowRunPolicy, Content: []byte(`apiVersion: core/v1
kind: RuleScheme
metadata: {scope: storefront, name: workflow_run_policy}
spec: {type: rule, oneShotRef: Workflow/global/shared-check}
`)},
	} {
		if _, _, err := repo.Write(t.Context(), &obj, "seed", ""); err != nil {
			t.Fatal(err)
		}
	}
	s := &runtimestore.MemoryStore{}
	for _, row := range []runtimestore.RunRow{
		{Run: 8, Workflow: "old", Status: "failed", Involved: "ChangePlan/shop/one", SpecJSON: `{"workflowScope":"shop"}`},
		{Run: 9, Workflow: "old", Status: "converged", Involved: "Issue/shop/one", SpecJSON: `{"workflowScope":"shop"}`},
	} {
		if err := s.AppendRun(row); err != nil {
			t.Fatal(err)
		}
	}
	view := rcSpec
	view.Scope = "global"
	view.WorkflowRevision = 1
	view.Nodes = []workflow.NodeView{{Name: "check", Phase: "Executing", Unit: "agent", Provider: workflow.ProviderOpenAICLI, ContextFields: []string{"trigger"}}}
	opts := &workflow.RunOptions{Store: s, Specs: workflow.SpecFunc(func(string) workflow.SpecView { return view }), ReviewedSpec: func(scope, name string) workflow.SpecView {
		if scope == "global" && name == "shared-check" {
			return view
		}
		return workflow.SpecView{}
	}}
	rl := workflow.NewRunLog(opts)
	ap := &fakeControlApplier{}
	ts := httptest.NewServer(New(sch, repo, ap, nil, fakeTriggers{}, rl, nil, nil, nil, WithManualRun(rl), WithRunRecordStore(s)))
	defer ts.Close()
	const path = "/v1/workflows/one-shot"
	preview := httpGet(t, ts, path+"?forkRun=9")
	if preview["system"] != "shop" || preview["sourceWorkflow"] != "Workflow/shop/old" {
		t.Fatalf("preview %v", preview)
	}
	route := preview["route"].(map[string]any)
	if route["workflowRef"] != "Workflow/global/shared-check" || route["policyRef"] != "RuleScheme/storefront/workflow_run_policy" {
		t.Fatal(route)
	}
	body := map[string]any{"forkRun": 9, "system": "shop", "intent": "核对清单", "context": "只读验收", "requestKey": "request-009", "route": route}
	post := func(want int) int64 {
		t.Helper()
		raw, _ := json.Marshal(body)
		code, data := rcPost(t, ts, path, string(raw), adminSubject)
		if code != want {
			t.Fatalf("%d (want %d) %v", code, want, data)
		}
		if want != 202 {
			return 0
		}
		if data["status"] != "queued" || data["workflow"] != "shared-check" {
			t.Fatal(data)
		}
		return int64(data["run"].(float64))
	}
	body["nodes"] = true
	post(400)
	delete(body, "nodes")
	body["system"] = "other"
	post(409)
	body["system"] = "shop"
	body["forkRun"] = 8
	post(409)
	body["forkRun"] = 9
	route["policyRevision"] = 22
	post(409)
	route["policyRevision"] = 1
	view.WorkflowRevision = 2
	post(409)
	view.WorkflowRevision = 1
	view.Nodes[0].ContextFields = nil
	post(409)
	view.Nodes[0].ContextFields = []string{"trigger"}
	id := post(202)
	if id <= 9 || post(202) != id {
		t.Fatal("retry created a second run")
	}
	body["context"] = "changed"
	post(409)
	body["requestKey"] = "request-010"
	post(409)
	delete(body, "forkRun")
	other := post(202)
	if other == id || len(ap.objs) > 0 {
		t.Fatal("new job must only write a run")
	}
	recovered := workflow.NewRunLog(opts)
	run, ok := findRunForTrace(recovered, s, id)
	if !ok || run.RunRequest == nil || run.RunRequest.Intent != "核对清单" || run.RunRequest.Context != "只读验收" || run.RunRequest.System != "shop" || run.ReplayOf != 9 || run.Workflow != "shared-check" || run.Status != "queued" {
		t.Fatalf("restored: %+v", run)
	}
	old, ok := findRunForTrace(recovered, s, 9)
	if !ok || old.Workflow != "old" || old.Status != "converged" || old.RunRequest != nil {
		t.Fatal("source changed")
	}
	view.WorkflowRevision = 2
	changed, _ := findRunForTrace(workflow.NewRunLog(opts), s, id)
	if changed.Status != "failed" {
		t.Fatal("restart silently picked up new workflow")
	}
}
