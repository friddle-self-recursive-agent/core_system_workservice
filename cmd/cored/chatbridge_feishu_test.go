package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/chatbridge"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestChatBridgeIdentity(t *testing.T) {
	u := &repository.Object{Kind: "User", Scope: "global", Name: "operator", Content: []byte("spec: {feishuAccountId: ou_test, roles: [role/global/admin], contact: {email: owner@example.test}}")}
	repo := &w7OwnerFakeRepo{objs: []*repository.Object{u}}
	id := talkIdentity(repo, permission.NewLoadedSystem(), "global")
	p, err := id(t.Context(), "", "owner@example.test", "bug")
	if err != nil || !p.Approve || !p.Call || p.ID != "ou_test" || p.User != "operator" {
		t.Fatal(p, err)
	}
	q, err := id(t.Context(), "ou_test", "", "task")
	if err != nil || !q.Call || !q.Read {
		t.Fatal(q, err)
	}
	ctx := q.Bind(t.Context())
	if repository.DocumentActor(ctx) != "user/global/operator" || !repository.DocumentAllowed(ctx, "global", "read") {
		t.Fatal("verified identity missing")
	}
	repo.objs = append(repo.objs, &repository.Object{Kind: "User", Scope: "global", Name: "other", Content: []byte("spec: {feishuAccountId: ou_test}")})
	for _, v := range [][2]string{{"ou_test", ""}, {"", "owner@example.test"}, {"unknown", ""}} {
		if x, _ := id(t.Context(), v[0], v[1], "task"); x.Read || x.ID != "" {
			t.Fatal("non-unique identity", x)
		}
	}
}

func TestChatBridgeRunReceipt(t *testing.T) {
	ctx := t.Context()
	// Bug reports are opt-in. This fixture models an installed explicit route.
	fixture := strings.Replace(string(setup.DefaultScheme()), "  dispatch:\n", "  dispatch:\n    - {on: BugReport, for: any, dispatch: workflows/cored-bug-report}\n", 1)
	sch, err := scheme.Load([]byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	sch.EnableDocuments()
	sessionpolicy.Register(sch)
	db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	boot := &coredStartup{scheme: sch, stores: &coredStores{repo: db}}
	if err := boot.seedBuiltins(ctx); err != nil {
		t.Fatal(err)
	}
	// The optional installer supplies this separate NodeExecuteOps object.
	raw := []byte(`apiVersion: core/v1
kind: NodeExecuteOps
metadata: {name: cored-bug-report, scope: global}
spec:
  name: cored-bug-report
  schemeMode: skip
  ops: [judge, issue]
  implementation: {type: builtin}
`)
	if err := seedObject(ctx, db, "NodeExecuteOps", "global", "cored-bug-report", raw); err != nil {
		t.Fatal(err)
	}
	bus := eventbus.NewBus(nil)
	b := newChatTaskBridge(&eventpub.Publisher{Sch: sch, Bus: bus}, sch, t.Logf)
	b.repo = db
	enableBug := false
	b.runs = workflow.NewRunLog(&workflow.RunOptions{
		EnabledRules: workflow.EnabledFunc(func(name string) (bool, bool) { return enableBug, name == "cored-bug-report" }),
		Specs: workflow.SpecFunc(func(name string) workflow.SpecView {
			obj, err := db.Get(ctx, "Workflow", "global", name)
			if err != nil {
				return workflow.SpecView{BindingError: err.Error()}
			}
			return boundWorkflowObject(ctx, db, obj)
		}),
		ChatRequest: func(rec workflow.TriggerRecord) (*workflow.RunRequest, error) { return chatRequest(ctx, db, rec.Note) },
		ReviewedSpec: func(scope, name string) workflow.SpecView {
			obj, err := db.Get(ctx, "Workflow", scope, name)
			if err != nil {
				return workflow.SpecView{BindingError: err.Error()}
			}
			return boundWorkflowObject(ctx, db, obj)
		},
	})
	hub := workflow.NewTriggerHub(nil)
	hub.BindRuns(b.runs)
	hub.WireExecutor(workflow.ExecWorkflow)
	stop := hub.AttachDispatch(bus, sch.DispatchRules())
	defer stop()
	r := chatbridge.Request{Message: chatbridge.Message{Text: "/task 汇总记录"}, Key: "cb-1", Action: "task", Session: "sc-cb-1"}
	got, err := b.talkDispatch(ctx, r)
	if err != nil || got.Run <= 0 || got.Event == "" {
		t.Fatal(got, err)
	}
	r.Event, r.Run = got.Event, got.Run
	// The fixture deliberately has no CLI executor. This must be reported as
	// a failure, even though event publication and workflow dispatch succeeded.
	if match := b.talkResult(r); match.Run != got.Run || match.Event != got.Event || !match.Final || !strings.Contains(match.Text, "执行器未启用") {
		t.Fatal("task receipt mismatch", match)
	}
	r.Session = "sc-cb-other"
	if match := b.talkResult(r); match.Run != 0 {
		t.Fatal("receipt leaked")
	}
	r = chatbridge.Request{Message: chatbridge.Message{Text: "/bug wrong label"}, Key: "cb-2", Action: "bug", Session: "sc-cb-2"}
	if _, err = b.talkDispatch(ctx, r); err == nil {
		t.Fatal("bug bypassed approval")
	}
	r.DecisionID = "approval-2"
	if _, err = b.talkDispatch(ctx, r); err == nil {
		t.Fatal("disabled workflow started")
	}
	enableBug = true
	got, err = b.talkDispatch(ctx, r)
	if err != nil || got.Run == 0 || got.Event != "cb-2" {
		t.Fatalf("bug %+v %v", got, err)
	}
	rec, _ := b.runs.RunOf(got.Run)
	if rec.Workflow != "cored-bug-report" || b.runs.State().Started != 2 || b.talkResult(r).Run != got.Run {
		t.Fatalf("bug routed incorrectly: %s run %d type %s", rec.Workflow, rec.Run, rec.Type)
	}
	if rec.Involved != sessionchat.ChatTaskInvolved(r.Session) {
		t.Fatal(rec.Involved)
	}
}

func TestChatBridgeDirectoryAndRealRehearsalRoles(t *testing.T) {
	repo := &w7OwnerFakeRepo{objs: []*repository.Object{{Kind: "User", Scope: "global", Name: "member", Content: []byte("spec: {roles: [role/global/admin], contact: {email: member@example.test}}")}}}
	directory := func(context.Context) (map[string]string, error) {
		return map[string]string{"member@example.test": "ou_test"}, nil
	}
	id := talkIdentity(repo, permission.NewLoadedSystem(), "global", directory)
	for _, key := range []string{"ou_test", "rehearsal:member@example.test"} {
		u, e := id(t.Context(), key, "", "task")
		if e != nil || !u.Approve || u.User != "member" || u.ID != key {
			t.Fatal(u, e)
		}
	}
	repo.objs[0].Content = []byte("spec: {roles: [role/global/admin], feishuAccountId: ou_other, contact: {email: member@example.test}}")
	if u, _ := id(t.Context(), "ou_test", "", "task"); u.Read {
		t.Fatal("conflicting mapping")
	}
	repo.objs[0].Content = []byte("spec: {roles: [], contact: {email: member@example.test}}")
	if u, _ := id(t.Context(), "rehearsal:member@example.test", "", "task"); u.Read || u.Call || u.Approve {
		t.Fatal("rehearsal elevated role")
	}
}
