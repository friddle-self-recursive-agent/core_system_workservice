package apiserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/assistance"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type assistFixture struct {
	sch      *scheme.Scheme
	repo     *repository.SQLiteRepo
	engine   *apply.Engine
	perm     *permission.System
	life     *systemLifecycle
	mux      *http.ServeMux
	bus      *eventbus.Bus
	runner   *fakeManualRun
	runs     *w7refRuns
	mu       sync.Mutex
	approval []opslog.ApprovalLog
}

func assistScheme(runtime string) string {
	rt := ""
	if runtime != "" {
		rt = "\n  runtime:\n" + runtime
	}
	return `apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
    - {kind: ServiceDesc, builtin: true, storage: systems/<name>/system.yaml}
    - {kind: Task, storage: "global/tasks/<name>.yaml | systems/<s>/tasks/<name>.yaml"}
    - {kind: Workflow, storage: global/workflows/<name>.yaml}
    - {kind: Provider, storage: global/providers/<name>.yaml}
  eventTypes:
    - {type: ApprovalGranted, source: human, defaultLevel: info, route: dead-letter}
    - {type: ApprovalNeeded, source: core, defaultLevel: warn, route: notification/*}` + rt + `
`
}

func newAssistFixture(t *testing.T, runtime string) *assistFixture {
	t.Helper()
	sch, err := scheme.Load([]byte(assistScheme(runtime)))
	if err != nil {
		t.Fatal(err)
	}
	sch.EnableDocuments()
	sch.EnableLifecycle()
	repo, err := repository.OpenSQLite(t.TempDir()+"/docs.db", sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	perm := permission.NewLoadedSystem()
	engine := &apply.Engine{Sch: sch, Repo: repo, Perm: perm}
	bus := eventbus.NewBus(nil)
	pub := &eventpub.Publisher{Sch: sch, Bus: bus, Perm: perm}
	runner := &fakeManualRun{out: workflow.StartOutcome{Accepted: true, RunID: 1}}
	runs := &w7refRuns{}
	f := &assistFixture{sch: sch, repo: repo, engine: engine, perm: perm, bus: bus, runner: runner, runs: runs}
	d := &deps{sch: sch, objects: repo, applier: engine, publisher: pub,
		logApproval: func(row opslog.ApprovalLog) {
			f.mu.Lock()
			f.approval = append(f.approval, row)
			f.mu.Unlock()
		},
		o: &options{bus: bus, perm: perm, manualRun: runner}}
	d.runs = runs
	f.life = &systemLifecycle{deps: d}
	f.mux = http.NewServeMux()
	registerLifecycle(d, f.mux)
	return f
}

func (f *assistFixture) ctx() context.Context {
	return repository.WithDocumentAccess(context.Background(), "test", func(_, _ string) bool { return true })
}

func (f *assistFixture) put(t *testing.T, objs ...*lc.Object) {
	t.Helper()
	for _, o := range objs {
		if _, _, err := f.repo.Write(f.ctx(), o, "test", ""); err != nil {
			t.Fatalf("%s: %v", lc.ID(o), err)
		}
	}
}

func (f *assistFixture) system(t *testing.T, name, parent string, directEdit bool) {
	t.Helper()
	f.put(t, lc.Body("ServiceDesc", name, name, lc.Map{
		"goalRef": name + "/docs/goal.md", "descRef": name + "/docs/desc.md",
		"parent": parent, "directEdit": directEdit,
	}, nil, 0))
}

func (f *assistFixture) addRoles(t *testing.T, roles map[string]string) {
	t.Helper()
	var docs []permission.ObjectDoc
	for name, scope := range roles {
		docs = append(docs, permission.ObjectDoc{Kind: schemelib.KindRole, Name: name, Scope: "global", Content: []byte(fmt.Sprintf(`apiVersion: core/v1
kind: Role
metadata: {name: %s, scope: global}
spec:
  permissions:
    - {scope: %q, actions: [write, read]}
`, name, scope))})
	}
	if err := f.perm.LoadObjects(docs); err != nil {
		t.Fatal(err)
	}
}

func (f *assistFixture) do(t *testing.T, path, method string, body any, subject string, auth bool) (int, map[string]any) {
	t.Helper()
	var r *http.Request
	switch v := body.(type) {
	case nil:
		r = httptest.NewRequest(method, path, nil)
	case string:
		r = httptest.NewRequest(method, path, strings.NewReader(v))
	default:
		b, _ := json.Marshal(v)
		r = httptest.NewRequest(method, path, strings.NewReader(string(b)))
	}
	if subject != "" {
		r.Header.Set(SubjectHeader, subject)
	}
	if auth {
		r = withSubjectSource(r, SubjectSourceSession)
	}
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (f *assistFixture) status(t *testing.T, name string) lc.SystemStatus {
	t.Helper()
	g, err := lc.Snapshot(f.ctx(), f.repo, f.sch)
	if err != nil {
		t.Fatal(err)
	}
	sys, ok := g.System(name)
	if !ok {
		return lc.SystemStatus{}
	}
	return sys.SystemStatus
}

func TestAssistantReportIntakePermissionsAndDepending(t *testing.T) {
	f := newAssistFixture(t, "")
	f.system(t, "team", "", false)
	f.system(t, "ops", "", false)
	f.system(t, "users", "team", false)
	f.system(t, "payroll", "team", false)
	f.system(t, "sso", "ops", false)
	f.system(t, "framework", "ops", true)
	f.addRoles(t, map[string]string{
		"sso-writer":   "systems/sso/*",
		"users-writer": "systems/users/*",
		"team-writer":  "systems/team/*",
	})
	admin := `{"user":"root","roles":["global/admin"]}`
	ssoSub := `{"user":"sso-agent","roles":["sso-writer"]}`
	usersSub := `{"user":"users-agent","roles":["users-writer"]}`
	teamSub := `{"user":"team-agent","roles":["team-writer"]}`
	report := func(target, source string, version int) map[string]any {
		return map[string]any{"target": target, "source": source, "version": version, "summary": "联调失败请求协助"}
	}

	// No authenticated subject is rejected (no bypass).
	if code, _ := f.do(t, "/v1/system/lifecycle/assistant-report", "POST", report("users", "sso", 1), "", false); code != 403 {
		t.Fatalf("anonymous intake=%d", code)
	}
	// Default all-access agent never enters depending.
	if code, out := f.do(t, "/v1/system/lifecycle/assistant-report", "POST", report("users", "sso", 1), admin, true); code != 409 || !strings.Contains(fmt.Sprint(out["error"]), "无需协助") {
		t.Fatalf("admin direct intake=%d %v", code, out)
	}
	if got := f.status(t, "users"); got.State != "insync" || got.AssistVersion != 0 {
		t.Fatalf("admin all-access produced depending: %+v", got)
	}
	// Raw /v1/apply path uses the same subject policy for pending reports.
	_, err := f.engine.Apply(f.ctx(), assistance.Body("sso", "raw-admin", assistance.Spec{
		Target: "users", Source: "sso", Version: 1, Status: assistance.StatusPending, Summary: "raw",
	}), apply.Options{Subject: &permission.Subject{User: "root", Roles: []string{"global/admin"}}, FieldManager: "test"})
	if err == nil || !strings.Contains(err.Error(), "无需协助") {
		t.Fatalf("raw apply admin pending report=%v", err)
	}
	// Same system subtree direct path (shared ancestor system).
	if code, out := f.do(t, "/v1/system/lifecycle/assistant-report", "POST", report("payroll", "users", 1), usersSub, true); code != 409 || !strings.Contains(fmt.Sprint(out["error"]), "同属系统子树") {
		t.Fatalf("same group intake=%d %v", code, out)
	}
	// ancestor system (subtree) write permission direct path.
	if code, out := f.do(t, "/v1/system/lifecycle/assistant-report", "POST", report("payroll", "sso", 1), teamSub, true); code != 409 || !strings.Contains(fmt.Sprint(out["error"]), "无需协助") {
		t.Fatalf("group write intake=%d %v", code, out)
	}
	// directEdit framework exception.
	if code, out := f.do(t, "/v1/system/lifecycle/assistant-report", "POST", report("framework", "sso", 1), ssoSub, true); code != 409 || !strings.Contains(fmt.Sprint(out["error"]), "directEdit") {
		t.Fatalf("directEdit intake=%d %v", code, out)
	}
	// Explicit ancestor system workflow scope on edit-access.
	if code, out := f.do(t, "/v1/system/lifecycle/edit-access", "POST", map[string]any{"system": "payroll", "source": "sso", "workflowScope": "team"}, ssoSub, true); code != 200 || out["direct"] != true {
		t.Fatalf("edit-access workflow=%d %v", code, out)
	}
	// Permission-denied path: restricted writer reports for another subtree.
	if code, out := f.do(t, "/v1/system/lifecycle/edit-access", "POST", map[string]any{"system": "users"}, ssoSub, true); code != 200 || out["direct"] != false || out["action"] != "proposal" {
		t.Fatalf("edit-access proposal=%d %v", code, out)
	}

	code, out := f.do(t, "/v1/system/lifecycle/assistant-report", "POST", report("users", "sso", 1), ssoSub, true)
	if code != 200 || out["ok"] != true || out["report"] != "AssistantReport/sso/assist-users-sso-v1" {
		t.Fatalf("restricted intake=%d %v", code, out)
	}
	// Report persisted and traceable through apply (audit + object).
	if _, err := f.repo.Get(f.ctx(), schemelib.KindAssistantReport, "sso", "assist-users-sso-v1"); err != nil {
		t.Fatal("assistant report was not persisted:", err)
	}
	got := f.status(t, "users")
	if got.State != "depending" || got.AssistVersion != 1 || len(got.AssistDependsOn) != 1 ||
		got.AssistDependsOn[0].System != "sso" || got.AssistDependsOn[0].Version != 1 ||
		got.AssistDependsOn[0].Report != "AssistantReport/sso/assist-users-sso-v1" || got.Receipt == "" {
		t.Fatalf("depending state=%+v", got)
	}
	if _, err := f.repo.Get(f.ctx(), "ChangePlan", "users", strings.TrimPrefix(got.Receipt, "ChangePlan/users/")); err != nil {
		t.Fatal("depending receipt missing:", err)
	}
	// Repeated intake is idempotent.
	code2, out2 := f.do(t, "/v1/system/lifecycle/assistant-report", "POST", report("users", "sso", 1), ssoSub, true)
	if code2 != 200 || out2["ok"] != true {
		t.Fatalf("repeat intake=%d %v", code2, out2)
	}
	again := f.status(t, "users")
	if again.State != "depending" || again.Receipt != got.Receipt || again.AssistVersion != 1 {
		t.Fatalf("repeat changed state: %+v vs %+v", again, got)
	}

	// Completion releases the target into replanning with the assistance version.
	done := report("users", "sso", 1)
	done["status"] = "completed"
	if code, out := f.do(t, "/v1/system/lifecycle/assistant-report", "POST", done, ssoSub, true); code != 200 || out["ok"] != true {
		t.Fatalf("completion=%d %v", code, out)
	}
	released := f.status(t, "users")
	if released.State != "syncing" || released.AssistVersion != 1 || len(released.AssistDependsOn) != 0 || released.Receipt == got.Receipt {
		t.Fatalf("release state=%+v", released)
	}
	rec, err := f.repo.Get(f.ctx(), "ChangePlan", "users", strings.TrimPrefix(released.Receipt, "ChangePlan/users/"))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := lc.ReadPlan(rec)
	if err != nil || plan.AssistVersion != 1 || plan.Loop == nil || plan.Loop.From != "depending" || plan.Loop.State != "syncing" || plan.Loop.AssistVersion != 1 {
		t.Fatalf("resume plan=%+v err=%v", plan, err)
	}
}

func TestAssistantReportVersionRulesAndCycle(t *testing.T) {
	f := newAssistFixture(t, "    assistance: {maxVersion: 2}")
	f.system(t, "a", "", false)
	f.system(t, "b", "", false)
	f.addRoles(t, map[string]string{
		"a-writer": "systems/a/*",
		"b-writer": "systems/b/*",
	})
	aSub := `{"user":"a-agent","roles":["a-writer"]}`
	bSub := `{"user":"b-agent","roles":["b-writer"]}`
	report := func(target, source string, version int, name, status string) map[string]any {
		m := map[string]any{"target": target, "source": source, "version": version, "summary": "协助请求"}
		if name != "" {
			m["name"] = name
		}
		if status != "" {
			m["status"] = status
		}
		return m
	}
	// Max version blocked with a clear reason, no wrap-around.
	if code, out := f.do(t, "/v1/system/lifecycle/assistant-report", "POST", report("b", "a", 3, "", ""), aSub, true); code != 400 || !strings.Contains(fmt.Sprint(out["error"]), "超过上限 2") {
		t.Fatalf("max version=%d %v", code, out)
	}
	if _, err := f.repo.List(f.ctx(), schemelib.KindAssistantReport, ""); err != nil {
		t.Fatal(err)
	}
	if got := f.status(t, "b"); got.State != "insync" || got.AssistVersion != 0 {
		t.Fatalf("rejected report changed state: %+v", got)
	}
	// Monotonic version per edge.
	if code, out := f.do(t, "/v1/system/lifecycle/assistant-report", "POST", report("b", "a", 1, "first", ""), aSub, true); code != 200 || out["ok"] != true {
		t.Fatalf("v1=%d %v", code, out)
	}
	if code, out := f.do(t, "/v1/system/lifecycle/assistant-report", "POST", report("b", "a", 1, "duplicate", ""), aSub, true); code != 400 || !strings.Contains(fmt.Sprint(out["error"]), "严格递增") {
		t.Fatalf("monotonic=%d %v", code, out)
	}
	// A later version can be submitted and completed first, satisfying lower pending versions.
	if code, out := f.do(t, "/v1/system/lifecycle/assistant-report", "POST", report("b", "a", 2, "", ""), aSub, true); code != 200 || out["ok"] != true {
		t.Fatalf("v2=%d %v", code, out)
	}
	if got := f.status(t, "b"); got.State != "depending" || got.AssistVersion != 2 {
		t.Fatalf("v2 depending=%+v", got)
	}
	if code, out := f.do(t, "/v1/system/lifecycle/assistant-report", "POST", report("b", "a", 2, "", "completed"), aSub, true); code != 200 || out["ok"] != true {
		t.Fatalf("complete v2=%d %v", code, out)
	}
	got := f.status(t, "b")
	if got.State != "syncing" || got.AssistVersion != 2 || len(got.AssistDependsOn) != 0 {
		t.Fatalf("v2 completion did not satisfy v1/v2: %+v", got)
	}
	// Cycle: b -> a pending already? After v2 completion completion edge version 2 satisfies; use fresh pair a<->b with new versions not possible monotonic? Use another edge b target source a v? max 2 reached; use target a source b and target b source a? b→a pending no longer pending (v1 satisfied, v2 complete). Instead revert using a new fixture for cycle.
	f2 := newAssistFixture(t, "    assistance: {maxVersion: 5}")
	f2.system(t, "a", "ga", false)
	f2.system(t, "b", "gb", false)
	f2.addRoles(t, map[string]string{"a-writer": "systems/a/*", "b-writer": "systems/b/*"})
	if code, out := f2.do(t, "/v1/system/lifecycle/assistant-report", "POST", report("b", "a", 1, "", ""), aSub, true); code != 200 || out["ok"] != true {
		t.Fatalf("cycle first=%d %v", code, out)
	}
	if code, out := f2.do(t, "/v1/system/lifecycle/assistant-report", "POST", report("a", "b", 1, "", ""), bSub, true); code != 400 || !strings.Contains(fmt.Sprint(out["error"]), "成环") {
		t.Fatalf("cycle rejected=%d %v", code, out)
	}
	// Raw persisted cycle is blocked again during resolution.
	f2.put(t, assistance.Body("b", "raw-cycle", assistance.Spec{Target: "a", Source: "b", Version: 1, Status: "pending", Summary: "raw"}))
	if _, err := f2.life.resolveAssistance(f2.ctx()); err == nil || !strings.Contains(err.Error(), "成环") {
		t.Fatalf("raw cycle resolve=%v", err)
	}
}

func setupAssistanceApprovalTarget(t *testing.T, f *assistFixture) {
	t.Helper()
	f.put(t,
		lc.Body("ServiceDesc", "users", "users", lc.Map{
			"goalRef": "users/docs/goal.md", "descRef": "users/docs/desc.md",
			"parent": "", "schemeRef": "SystemScheme/users/default",
		}, nil, 0),
		lc.Body("ServiceDesc", "sso", "sso", lc.Map{
			"goalRef": "sso/docs/goal.md", "descRef": "sso/docs/desc.md", "parent": "",
		}, nil, 0),
		lc.Body("Workflow", "global", "test", lc.Map{"enabled": true}, nil, 0),
		lc.Body("SystemScheme", "users", "default", lc.Map{
			"approval": lc.Map{"mode": "human", "authLevel": 1},
			"workflows": lc.Map{
				"document": "Workflow/global/test", "development": "Workflow/global/test",
				"deployment": "Workflow/global/test", "verification": "Workflow/global/test",
			},
		}, nil, 0))
	f.addRoles(t, map[string]string{"sso-writer": "systems/sso/*"})
}

func submitAssistancePair(t *testing.T, f *assistFixture) {
	t.Helper()
	sub := `{"user":"sso-agent","roles":["sso-writer"]}`
	pending := map[string]any{"target": "users", "source": "sso", "version": 1, "summary": "请求协助"}
	if code, out := f.do(t, "/v1/system/lifecycle/assistant-report", "POST", pending, sub, true); code != 200 || out["ok"] != true {
		t.Fatalf("pending=%d %v", code, out)
	}
	if got := f.status(t, "users"); got.State != "depending" || got.AssistVersion != 1 {
		t.Fatalf("not depending: %+v", got)
	}
	done := map[string]any{"target": "users", "source": "sso", "version": 1, "summary": "请求协助", "status": "completed"}
	if code, out := f.do(t, "/v1/system/lifecycle/assistant-report", "POST", done, sub, true); code != 200 || out["ok"] != true {
		t.Fatalf("completed=%d %v", code, out)
	}
	released := f.status(t, "users")
	if released.State != "syncing" || released.AssistVersion != 1 {
		t.Fatalf("not released: %+v", released)
	}
	rec, err := f.repo.Get(f.ctx(), "ChangePlan", "users", strings.TrimPrefix(released.Receipt, "ChangePlan/users/"))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := lc.ReadPlan(rec)
	if err != nil || plan.AssistVersion != 1 || plan.Loop == nil || plan.Loop.Mode != "human" || len(plan.Stages) == 0 {
		t.Fatalf("resume plan=%+v err=%v", plan, err)
	}
}

func TestAssistanceApprovalDefaultAndAutoApprove(t *testing.T) {
	// Default: assistance follows the existing approval flow; a human policy waits.
	f := newAssistFixture(t, "")
	setupAssistanceApprovalTarget(t, f)
	submitAssistancePair(t, f)
	if err := f.life.reconcile(f.ctx()); err != nil {
		t.Fatal(err)
	}
	if f.runner.calls != 0 {
		t.Fatalf("default approval auto-dispatched %d runs", f.runner.calls)
	}
	if len(f.approval) != 0 {
		t.Fatalf("default approval wrote %+v", f.approval)
	}
	if got := f.status(t, "users"); got.State != "syncing" {
		t.Fatalf("default approval changed state: %+v", got)
	}

	// Configured auto-pass: all assistance stages are approved via the existing
	// approval ledger and ApprovalGranted event.
	f2 := newAssistFixture(t, "    assistance: {autoApprove: true}")
	setupAssistanceApprovalTarget(t, f2)
	ch, cancel := f2.bus.Subscribe(schemelib.EventTypeApprovalGranted)
	defer cancel()
	submitAssistancePair(t, f2)
	before := f2.status(t, "users")
	if err := f2.life.reconcile(f2.ctx()); err != nil {
		t.Fatal(err)
	}
	if f2.runner.calls != 1 {
		t.Fatalf("auto-pass did not dispatch: %d", f2.runner.calls)
	}
	f2.mu.Lock()
	rows := append([]opslog.ApprovalLog(nil), f2.approval...)
	f2.mu.Unlock()
	if len(rows) == 0 || rows[0].Decision != opslog.DecisionGranted || rows[0].FieldManager != assistance.FieldManagerAuto ||
		rows[0].JudgedBy != "cored:assistance" || rows[0].ReasonRef != "assistance:auto:v1" {
		t.Fatalf("auto approval row=%+v", rows)
	}
	select {
	case ev := <-ch:
		if ev.Type != schemelib.EventTypeApprovalGranted || ev.Involved != before.Receipt || !strings.HasPrefix(ev.DedupKey, "assistance:") || ev.Source != eventpub.SourceSystem {
			t.Fatalf("approval event=%+v", ev)
		}
	default:
		t.Fatal("missing ApprovalGranted event for auto-pass")
	}
	after := f2.status(t, "users")
	if after.State != "syncing" || after.StageState == "" || after.StageState == "AwaitingApproval" {
		t.Fatalf("stage was not approved/dispatched: %+v", after)
	}
}

func (f *assistFixture) completeAssistRun(t *testing.T, system string, version int) {
	t.Helper()
	g, err := lc.Snapshot(f.ctx(), f.repo, f.sch)
	if err != nil {
		t.Fatal(err)
	}
	sys, ok := g.System(system)
	if !ok {
		t.Fatal("missing system", system)
	}
	p := lc.Plan{Operation: "state", Target: sys.Root, Phase: "Completed", Systems: []string{system},
		Digest: lc.Hash(fmt.Sprintf("assist-run-%s-v%d-%d", system, version, sys.Sequence+1)),
		Loop:   &lc.SystemLoop{System: system, State: "insync", Sequence: sys.Sequence + 1, Mode: "auto", Level: 1, AssistVersion: version}}
	f.put(t, p.Record(sys.Scope, 0))
}

func TestAssistanceLayeredResolutionVersionedRuns(t *testing.T) {
	f := newAssistFixture(t, "    assistance: {maxVersion: 3}")
	f.system(t, "a", "", false)
	f.system(t, "b", "", false)
	f.system(t, "c", "gc", false)
	f.addRoles(t, map[string]string{
		"a-writer": "systems/a/*",
		"c-writer": "systems/c/*",
	})
	aSub := `{"user":"a-agent","roles":["a-writer"]}`
	cSub := `{"user":"c-agent","roles":["c-writer"]}`
	send := func(subject, target, source string, version int, status string) {
		t.Helper()
		body := map[string]any{"target": target, "source": source, "version": version, "summary": "协助请求"}
		if status != "" {
			body["status"] = status
		}
		if code, out := f.do(t, "/v1/system/lifecycle/assistant-report", "POST", body, subject, true); code != 200 || out["ok"] != true {
			t.Fatalf("report %s<-%s v%d: %d %v", target, source, version, code, out)
		}
	}
	// c assists a; a assists b: layered chain b -> a -> c.
	send(cSub, "a", "c", 1, "")
	if got := f.status(t, "a"); got.State != "depending" || got.AssistVersion != 1 || got.AssistDependsOn[0].System != "c" {
		t.Fatalf("a depending=%+v", got)
	}
	send(aSub, "b", "a", 1, "")
	if got := f.status(t, "b"); got.State != "depending" || got.AssistVersion != 1 || got.AssistDependsOn[0].System != "a" {
		t.Fatalf("b depending=%+v", got)
	}
	// A later version 2 is requested and completed first; it satisfies v1 too.
	send(cSub, "a", "c", 2, "")
	if got := f.status(t, "a"); got.State != "depending" || got.AssistVersion != 2 || got.AssistDependsOn[0].Version != 2 {
		t.Fatalf("a v2 depending=%+v", got)
	}
	f.completeAssistRun(t, "c", 2)
	if _, err := f.life.resolveAssistance(f.ctx()); err != nil {
		t.Fatal(err)
	}
	aState := f.status(t, "a")
	if aState.State != "syncing" || aState.AssistVersion != 2 {
		t.Fatalf("a did not release after c v2: %+v", aState)
	}
	// b still waits for a's own assistance run.
	if got := f.status(t, "b"); got.State != "depending" || got.AssistVersion != 1 {
		t.Fatalf("b released too early: %+v", got)
	}
	// a completes the run version 2 -> b releases (layer by layer).
	f.completeAssistRun(t, "a", 2)
	if _, err := f.life.resolveAssistance(f.ctx()); err != nil {
		t.Fatal(err)
	}
	bState := f.status(t, "b")
	if bState.State != "syncing" || bState.AssistVersion != 1 || len(bState.AssistDependsOn) != 0 {
		t.Fatalf("b did not release after a v2: %+v", bState)
	}
	// Repeating resolution is deterministic and idempotent.
	before := f.status(t, "b").Receipt
	if _, err := f.life.resolveAssistance(f.ctx()); err != nil {
		t.Fatal(err)
	}
	if after := f.status(t, "b").Receipt; after != before {
		t.Fatalf("resolution repeated writes: %s -> %s", before, after)
	}
}
