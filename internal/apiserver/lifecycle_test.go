package apiserver

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSystemLifecycleAPI(t *testing.T) {
	sch, e := scheme.Load([]byte(`apiVersion: core/v1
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
`))
	if e != nil {
		t.Fatal(e)
	}
	sch.EnableDocuments()
	sch.EnableLifecycle()
	repo, e := repository.OpenSQLite(t.TempDir()+"/test.db", sch, nil, "")
	if e != nil {
		t.Fatal(e)
	}
	defer repo.Close()
	ctx := context.Background()
	perm := permission.NewLoadedSystem()
	a := &apply.Engine{Sch: sch, Repo: repo, Perm: perm}
	runner := &fakeManualRun{out: workflow.StartOutcome{Accepted: true, RunID: 89}}
	chat := &sessionchat.Service{}
	bus := eventbus.NewBus(nil)
	d := &deps{sch: sch, objects: repo, applier: a, publisher: &eventpub.Publisher{Sch: sch, Bus: bus}, o: &options{bus: bus, perm: perm, chat: chat, manualRun: runner}}
	mux := http.NewServeMux()
	registerLifecycle(d, mux)
	post := func(path string, body any, auth bool, code int) []byte {
		t.Helper()
		b, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "/v1/system/lifecycle"+path, strings.NewReader(string(b)))
		req.Header.Set(SubjectHeader, `{"user":"operator","roles":["global/admin"]}`)
		if auth {
			req = withSubjectSource(req, SubjectSourceSession)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != code {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	plan := func(q lc.Request) lc.Plan {
		t.Helper()
		var p lc.Plan
		if e := json.Unmarshal(post("", q, true, 200), &p); e != nil {
			t.Fatal(e)
		}
		if len(p.Blockers) > 0 || len(p.Warnings) > 0 && q.State != "delete" {
			t.Fatal(p)
		}
		return p
	}
	q := lc.Request{Operation: "init", System: "sample", Task: true}
	post("/worker-failure", nil, false, 403)
	post("/worker-failure", nil, true, 503)
	post("", q, false, 403)
	p := plan(q)
	if _, err := repo.Get(ctx, "ServiceDesc", "sample", "sample"); err == nil {
		t.Fatal("preview stored object")
	}
	q.Confirm = p.Digest
	p = plan(q)
	if p.Receipt == "" || p.TaskRef == "" {
		t.Fatal(p)
	}
	post("", q, true, 409)
	q = lc.Request{Operation: "sync", System: "sample"}
	p = plan(q)
	q.Confirm = p.Digest
	p = plan(q)
	if p.Phase != "DocumentsSynced" {
		t.Fatal(p)
	}
	q.Confirm = ""
	p = plan(q)
	if p.Sync.Same < 10 || p.Sync.Create != 0 || p.Sync.Update != 0 {
		t.Fatal(p.Sync)
	}
	if owner, ok := sch.ScopeSystem("sample"); !ok || owner != "sample" {
		t.Fatal("new system documents must be addressable in their own scope")
	}
	for _, admin := range []bool{false, true} {
		viewReq := httptest.NewRequest("GET", "/v1/system/observations?system=sample", nil)
		viewReq.Header.Set(SubjectHeader, `{"user":"operator","roles":["global/admin"]}`)
		want := 403
		if admin {
			viewReq = withSubjectSource(viewReq, SubjectSourceSession)
			want = 200
		}
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, viewReq)
		if response.Code != want {
			t.Fatalf("admin=%v observation status=%d", admin, response.Code)
		}
		req := httptest.NewRequest("GET", "/v1/concepts", nil)
		req.Header.Set(SubjectHeader, `{"user":"operator","roles":["global/admin"]}`)
		if admin {
			req = withSubjectSource(req, SubjectSourceSession)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		var graph lc.Graph
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &graph) != nil || len(graph.Kinds) == 0 {
			t.Fatalf("invalid concept graph, status %d", w.Code)
		}
		if !admin {
			if graph.Nodes != nil || graph.Systems != nil || len(graph.Plans) != 0 || len(graph.EventTypes) != 0 {
				t.Fatal("unauthenticated graph exposed instance data")
			}
			continue
		}
		overview := 0
		for _, n := range graph.Nodes {
			if n.Managed && n.Owner == "sample" && n.TopicKey == "Overview" && n.Topic == "系统概览" {
				overview++
			}
		}
		if overview != 1 || len(graph.EventTypes) != len(graph.Events) || len(graph.EventTypes) == 0 {
			t.Fatalf("missing topic or event metadata: %d overview, %d/%d events", overview, len(graph.EventTypes), len(graph.Events))
		}
		gzReq := httptest.NewRequest("GET", "/v1/concepts", nil)
		gzReq.Header.Set(SubjectHeader, `{"user":"operator","roles":["global/admin"]}`)
		gzReq = withSubjectSource(gzReq, SubjectSourceSession)
		gzReq.Header.Set("Accept-Encoding", "br, gzip;q=0.8")
		gzW := httptest.NewRecorder()
		mux.ServeHTTP(gzW, gzReq)
		if gzW.Code != 200 || gzW.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(gzW.Header().Get("Vary"), "Accept-Encoding") {
			t.Fatalf("gzip concept graph status=%d encoding=%q vary=%q", gzW.Code, gzW.Header().Get("Content-Encoding"), gzW.Header().Get("Vary"))
		}
		zr, err := gzip.NewReader(gzW.Body)
		if err != nil {
			t.Fatalf("gzip reader: %v", err)
		}
		var gzGraph lc.Graph
		if err := json.NewDecoder(zr).Decode(&gzGraph); err != nil {
			t.Fatalf("decode gzip concept graph: %v", err)
		}
		if err := zr.Close(); err != nil {
			t.Fatalf("close gzip reader: %v", err)
		}
		if len(gzGraph.Kinds) != len(graph.Kinds) || len(gzGraph.Nodes) != len(graph.Nodes) {
			t.Fatalf("gzip concept graph mismatch: kinds %d/%d nodes %d/%d", len(gzGraph.Kinds), len(graph.Kinds), len(gzGraph.Nodes), len(graph.Nodes))
		}
		plainReq := httptest.NewRequest("GET", "/v1/concepts", nil)
		plainReq.Header.Set(SubjectHeader, `{"user":"operator","roles":["global/admin"]}`)
		plainReq = withSubjectSource(plainReq, SubjectSourceSession)
		plainReq.Header.Set("Accept-Encoding", "gzip;q=0")
		plainW := httptest.NewRecorder()
		mux.ServeHTTP(plainW, plainReq)
		if plainW.Code != 200 || plainW.Header().Get("Content-Encoding") != "" {
			t.Fatalf("gzip;q=0 should stay plain: status=%d encoding=%q", plainW.Code, plainW.Header().Get("Content-Encoding"))
		}
	}
	for _, o := range []*repository.Object{lc.Body("Workflow", "global", "test", lc.Map{"enabled": true}, nil, 0), lc.Body("ChangeScheme", "sample", "docs", lc.Map{"triggers": []string{"SystemChannel"}, "stages": []string{"document", "deployment"}, "workflows": lc.Map{"deployment": "Workflow/global/test"}}, nil, 0)} {
		if _, _, err := repo.Write(ctx, o, "test", ""); err != nil {
			t.Fatal(err)
		}
	}
	if chat.SystemFileChanged(ctx, "code", "systems/sample/system.yaml", "abc") != "" {
		t.Fatal("design must not enqueue work")
	}
	if lc.Admission(ctx, repo, sch, "", "Workflow/global/test", "ManualRun") == "" {
		t.Fatal("global workflow escaped system binding")
	}
	if reason := lc.Admission(ctx, repo, sch, "", "Workflow/sample/business", "ManualRun"); reason == "" {
		t.Fatal("design bypass")
	}
	q = lc.Request{Operation: "state", System: "sample", State: "syncing"}
	p = plan(q)
	q.Confirm = p.Digest
	p = plan(q)
	receipt := p.Receipt
	if !strings.HasPrefix(receipt, "ChangePlan/sample/") {
		t.Fatal(receipt)
	}
	step := lc.Map{"ref": receipt, "revision": 2, "step": 1}
	post("/advance", step, true, 409)
	step["step"] = 0
	post("/advance", step, true, 200)
	step["step"] = 1
	post("/advance", step, true, 409)
	step["revision"] = 3
	post("/advance", step, true, 200)
	if runner.calls != 1 || runner.rec.Involved != receipt || runner.bind.Target != "test" {
		t.Fatal(runner)
	}

	if runner.rec.ChangeSystem != "sample" || runner.rec.ChangeApproval != "auto" {
		t.Fatal(runner.rec)
	}
	l := &systemLifecycle{deps: d}
	status := func(want string) lc.SystemStatus {
		t.Helper()
		m, err := lc.Statuses(ctx, repo)
		if err != nil || m["sample"].State != want {
			t.Fatalf("want %s: %#v %v", want, m, err)
		}
		return m["sample"]
	}
	ctx = repository.WithDocumentAccess(ctx, "system-channel", func(_, a string) bool { return a == "read" || a == "write" })
	tick := func() {
		t.Helper()
		if err := l.reconcile(ctx); err != nil {
			t.Fatal(err)
		}
	}
	runs := &w7refRuns{st: workflow.RunState{Runs: []workflow.RunRecord{{Run: 89, Status: workflow.RunConverged}}}}
	d.runs = runs
	tick()
	status("insync")
	event := func(version string) eventbus.Event {
		ev := eventbus.Event{Type: "SystemChannel", Source: "apply", Involved: "DesignDoc/shared/systems/sample/docs/a.md", Revision: version, Action: "update", DedupKey: "apply:doc:" + version}
		if err := bus.Publish(&ev); err != nil {
			t.Fatal(err)
		}
		return ev
	}
	reference := func(version string) {
		t.Helper()
		for _, kind := range []string{"DesignDoc", "Doc"} {
			ev := eventbus.Event{Type: "SystemChannel", Source: "apply", Involved: kind + "/shared/systems/sample/docs/how.md", DocType: "ReferenceDoc", Revision: version, Action: "update", DedupKey: kind + ":reference:" + version}
			if err := bus.Publish(&ev); err != nil || ev.ChangePlan != "" || !strings.HasPrefix(ev.Ref, "DocApply/") {
				t.Fatalf("reference should only create a receipt: %#v %v", ev, err)
			}
		}
	}
	reference("before")
	status("insync")
	ev := event("v1")
	if ev.ChangePlan == "" || !strings.HasPrefix(ev.Ref, "DocApply/") {
		t.Fatal(ev)
	}
	if event("v1").ChangePlan != "" {
		t.Fatal("duplicate")
	}
	reference("in-flight")
	if event("v2").ChangePlan != ev.ChangePlan {
		t.Fatal("pending revision not merged")
	}
	tick()
	if status("syncing").Receipt == ev.ChangePlan || runner.calls != 1 {
		t.Fatal("obsolete plan dispatched")
	}
	tick()
	tick()
	if runner.calls != 2 {
		t.Fatalf("auto calls %d", runner.calls)
	}
	runs.st.Runs[0].Status = workflow.RunFailed
	tick()
	if !strings.Contains(status("outofsync").Reason, "89") {
		t.Fatal("missing reason")
	}
	q.Confirm = ""
	p = plan(q)
	q.Confirm = p.Digest
	plan(q)
	status("syncing")
	for _, target := range []string{"disable", "predelete", "disable", "predelete", "delete"} {
		req := lc.Request{Operation: "state", System: "sample", State: target}
		r := plan(req)
		req.Confirm = r.Digest
		plan(req)
		status(target)
		if event(target+r.Digest).ChangePlan != "" {
			t.Fatal("blocked state dispatched")
		}
		if lc.Admission(ctx, repo, sch, "", "Workflow/sample/x", "ManualRun") == "" {
			t.Fatal("manual run bypass")
		}
	}
	if _, err := repo.Get(ctx, "ServiceDesc", "sample", "sample"); err != nil {
		t.Fatal("deleted physical declaration")
	}
	post("", lc.Request{Operation: "state", System: "sample", State: "syncing"}, true, 409)
}

func TestProviderObservationDoesNotReplan(t *testing.T) {
	for _, action := range []string{"ProviderUnavailable", "ProviderRecovered"} {
		e := eventbus.Event{Type: "SystemChannel", Involved: "Provider/global/svc", Source: "system", Action: action, Revision: "1"}
		if !isProviderObservation(e) || (&systemLifecycle{}).channel(e) != "" {
			t.Fatal("health transition entered the plan writer")
		}
		e.Source = "apply"
		if isProviderObservation(e) {
			t.Fatal("edited provider ignored")
		}
		e.Source = "system"
		e.Action = "ProviderDependencyChanged"
		if isProviderObservation(e) {
			t.Fatal("dependency edit ignored")
		}
	}
}
