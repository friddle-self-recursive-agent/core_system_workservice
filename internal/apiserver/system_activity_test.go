package apiserver

import (
	"context"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestActivityFiltersBeforePaging(t *testing.T) {
	db, err := opslog.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	server := evArchiveServer(t, db)
	base := time.Now().UTC()
	for i := 0; i <= 24; i++ {
		system := "shop-extra"
		if i == 0 {
			system = "shop"
		}
		at := base.Add(time.Duration(i) * time.Second)
		id := fmt.Sprintf("example-%d", i)
		if err := db.AppendEvent(opslog.EventLog{
			Ts: at, EventID: id, Type: "SystemChannel", Source: "human",
			Involved: "Workflow/" + system + "/run", Severity: "info", Note: "shop",
		}); err != nil {
			t.Fatal(err)
		}
		if err := db.AppendApproval(opslog.ApprovalLog{
			Ts: at, Obj: "Proposal/" + system + "/release", ApprovalID: id,
			Decision: opslog.DecisionGranted, ResourceVersion: int64(i + 1),
		}); err != nil {
			t.Fatal(err)
		}
	}
	code, result := evGet(t, server.URL+"/v1/events?view=catalog&system=shop&sort=time-desc")
	if code != 200 || result["count"] != float64(1) || result["hasMore"] != false ||
		result["events"].([]any)[0].(map[string]any)["eventId"] != "example-0" {
		t.Fatalf("wrong event page: %v", result)
	}
	d := &deps{}
	match := d.activityOwner(context.Background(), "shop")
	got, err := db.QueryApprovals(opslog.ApprovalQuery{Limit: 1, Match: match, Search: "ReLease"})
	if err != nil || len(got) != 1 || got[0].ResourceVersion != 1 {
		t.Fatalf("wrong approval page: %v, %v", got, err)
	}
	if got, err := db.QueryApprovals(opslog.ApprovalQuery{Match: match, Search: "absent"}); err != nil || len(got) != 0 {
		t.Fatalf("approval search ignored: %v, %v", got, err)
	}
	ctx := context.WithValue(context.Background(), visibilityKey{}, &consoleVisibility{read: func(string) bool { return false }})
	if !match("", "Task/other/a, ServiceDesc/global/shop") || match("global", "Task/global/shop") ||
		d.activityOwner(ctx, "shop")("shop", "Task/shop/a") {
		t.Fatal("incorrect object attribution or visibility")
	}
}

func TestSecretConsumersRespectVisibilityAndAllowSharedLeaves(t *testing.T) {
	provider := func(name, system, auth string) *repository.Object {
		return &repository.Object{Kind: "Provider", Scope: "global", Name: name,
			Content: []byte(fmt.Sprintf("apiVersion: core/v1\nkind: Provider\nmetadata: {scope: global, name: %s}\nspec: {system: %s, auth: {%s}}\n", name, system, auth))}
	}
	providers := []*repository.Object{
		provider("one", "shop", "secretRef: 'secret:shared', secret: {source: 'secret:shared'}"),
		provider("two", "all", "secret: {source: 'secret:shared'}"),
		provider("hidden", "other", "secretRef: 'secret:shared'"),
		provider("document", "shop", "secretRef: 'secret:document/example'"),
		provider("external", "shop", "secretRef: 'env:example'"),
	}
	ctx := context.WithValue(context.Background(), visibilityKey{}, &consoleVisibility{read: func(scope string) bool { return scope == "systems/shop" }})
	for _, system := range []string{"", "shop"} {
		refs := secretConsumers(ctx, providers, system)
		if len(refs) != 1 || !slices.Equal(refs["shared"], []string{"one", "two"}) {
			t.Fatalf("wrong references: %v", refs)
		}
	}
}

func TestWorkspaceSummariesAndRunSessions(t *testing.T) {
	sch := testSchemeRaw(t, `apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Task, storage: systems/<scope>/tasks/<name>.yaml}
    - {kind: Provider, storage: global/providers/<name>.yaml}
  docTypes:
    - {name: SessionLog, category: runtime}
`)
	store, err := runtimestore.Open("sqlite", filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for i, system := range []string{"shop", "other"} {
		if err := store.AppendRun(runtimestore.RunRow{Run: int64(i + 1), Workflow: "shared", Involved: "Task/" + system + "/sample", Status: "converged"}); err != nil {
			t.Fatal(err)
		}
	}
	src := &ctxFakeSrc{objs: []*repository.Object{
		{Kind: "SessionLog", Scope: "global", Name: "session-raw-run1-node"},
		{Kind: "SessionLog", Scope: "global", Name: "session-raw-run2-node"},
		{Kind: "Task", Scope: "shop", Name: "first", Content: []byte("status: {phase: queued}")},
		{Kind: "Task", Scope: "shop", Name: "second", Content: []byte("status: {phase: running}")},
		{Kind: "Task", Scope: "other", Name: "third", Content: []byte("status: {phase: running}")},
		{Kind: "Provider", Scope: "global", Name: "runner", Content: []byte("metadata: {name: runner, scope: global}\nspec: {kind: cli, connector: codex}")},
		{Kind: "Provider", Scope: "global", Name: "database", Content: []byte("metadata: {name: database, scope: global}\nspec: {kind: generic, connector: database}")},
	}}
	server := httptest.NewServer(New(sch, src, nil, nil, nil, workflow.NewRunLog(nil), nil, nil, nil, WithRunRecordStore(store)))
	defer server.Close()
	code, sessions := evGet(t, server.URL+"/v1/objects/SessionLog?limit=1&view=runs&system=shop")
	if code != 200 || sessions["count"] != float64(1) || sessions["items"].([]any)[0].(map[string]any)["run"] != float64(1) {
		t.Fatalf("wrong session: %v", sessions)
	}
	code, tasks := evGet(t, server.URL+"/v1/tasks?limit=1&source=task&scope=shop")
	if code != 200 || tasks["count"] != float64(2) || tasks["hasMore"] != true || len(tasks["items"].([]any)) != 1 {
		t.Fatalf("wrong task count: %v", tasks)
	}
	counts := tasks["phaseCounts"].(map[string]any)
	if counts["queued"] != float64(1) || counts["running"] != float64(1) {
		t.Fatalf("wrong phase counts: %v", counts)
	}
	code, providers := evGet(t, server.URL+"/v1/objects/Provider?scope=global&view=model-services")
	if code != 200 || providers["count"] != float64(2) {
		t.Fatalf("wrong catalogue: %v", providers)
	}
	for _, p := range providers["objects"].([]any) {
		ref := p.(map[string]any)
		if ref["modelService"] != (ref["name"] == "runner") {
			t.Fatalf("incorrect capability: %v", ref)
		}
	}
}
