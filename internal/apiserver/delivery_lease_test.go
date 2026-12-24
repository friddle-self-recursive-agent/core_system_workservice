package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestDeliveryLeaseSingleWriter(t *testing.T) {
	sch, err := scheme.Load([]byte("apiVersion: core/v1\nkind: Scheme\nmetadata: {name: t, scope: builtin}\nspec: {version: core/v1, kinds: [{kind: Scheme, storage: core/scheme.yaml}]}"))
	if err != nil {
		t.Fatal(err)
	}
	sch.EnableLifecycle()
	r, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "store.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	l := &systemLifecycle{deps: &deps{o: &options{}}}
	ctx := context.Background()
	var plans []lc.Plan
	for i := 0; i < 2; i++ {
		unit := fmt.Sprintf("unit%d", i)
		p := lc.Plan{Digest: lc.Hash(unit), Phase: "NeedsReview", Stages: []lc.Stage{{Unit: unit, Kind: "verification", State: "AwaitingApproval"}}, Delivery: &delivery.Snapshot{Config: delivery.Config{Units: []delivery.Unit{{Name: unit, Repo: "shared/repo"}}}}}
		o := p.Record(unit, 0)
		p.Receipt = lc.ID(o)
		if _, _, err = r.Write(ctx, o, "test", ""); err != nil {
			t.Fatal(err)
		}
		plans = append(plans, p)
	}
	var wg sync.WaitGroup
	wins := make(chan int, 2)
	for i, p := range plans {
		wg.Add(1)
		go func() {
			defer wg.Done()
			holder, err := l.reserveDelivery(ctx, r, p, 0)
			if err == nil && holder == "" {
				wins <- i
			}
		}()
	}
	wg.Wait()
	close(wins)
	if len(wins) != 1 {
		t.Fatal("nonexclusive reservation", len(wins))
	}
	winner := <-wins
	p := plans[winner]
	if holder, err := l.reserveDelivery(ctx, r, plans[1-winner], 0); err != nil || holder == "" {
		t.Fatal(holder, err)
	}
	p.Stages[0].State = "Succeeded"
	p.Phase = "Completed"
	if _, _, err = r.Write(ctx, p.Record(p.Stages[0].Unit, 1), "test", ""); err != nil {
		t.Fatal(err)
	}
	if holder, err := l.reserveDelivery(ctx, r, plans[1-winner], 0); err != nil || holder != "" {
		t.Fatal(holder, err)
	}
}

// The public preview/confirm route and the real dispatcher share a snapshot.
// Simulate a lost start acknowledgement and a design change while running.
func TestDeliveryLifecycleHTTP(t *testing.T) {
	sch, err := scheme.Load([]byte("apiVersion: core/v1\nkind: Scheme\nmetadata: {name: t, scope: builtin}\nspec: {version: core/v1, kinds: [{kind: Scheme, storage: core/scheme.yaml}, {kind: ServiceDesc, storage: 'systems/<name>/system.yaml'}, {kind: Workflow, storage: 'global/workflows/<name>.yaml'}]}"))
	if err != nil {
		t.Fatal(err)
	}
	sch.EnableDocuments()
	sch.EnableLifecycle()
	r, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ctx := repository.WithDocumentAccess(context.Background(), "test", func(_, a string) bool { return true })
	runner := &fakeManualRun{out: workflow.StartOutcome{Accepted: true, RunID: 37}}
	runs := &w7refRuns{}
	cfg := delivery.Config{Units: []delivery.Unit{{Name: "accounts", Repo: "api", WritePaths: []string{"user/"}, AcceptanceRefs: []string{"login"}}}, Acceptance: map[string]delivery.Criterion{"login": {Owner: "accounts", Level: "contract", Evidence: []string{"login-test"}}}}
	objs := []*lc.Object{lc.Body("ServiceDesc", "app", "app", lc.Map{"initialState": "design", "schemeRef": "default"}, nil, 0),
		lc.Body("Workflow", "global", "task", lc.Map{"enabled": true}, nil, 0), lc.Body("SystemScheme", "app", "default", lc.Map{"delivery": cfg, "workflows": lc.Map{"development": "Workflow/global/task", "verification": "Workflow/global/task"}}, nil, 0),
		lc.Body("ChangeScheme", "app", "code", lc.Map{"triggers": []string{"SystemChannel"}, "stages": []string{"development", "verification"}}, nil, 0)}
	for _, o := range objs {
		if _, _, err := r.Write(ctx, o, "fixture", ""); err != nil {
			t.Fatal(err)
		}
	}
	perm := permission.NewLoadedSystem()
	view := workflow.SpecView{Scope: "global", Nodes: []workflow.NodeView{{Name: "work", Unit: "agent"}, {Name: "format", Unit: "nodeExecute", NodeExecute: "NodeExecuteOps/global/format", Op: "check", SchemeVersions: map[string]int64{"NodeExecuteOps/global/format": 0}}}}
	d := &deps{sch: sch, objects: r, applier: &apply.Engine{Sch: sch, Repo: r}, runs: runs, publisher: &eventpub.Publisher{Sch: sch, Bus: eventbus.NewBus(nil)}, o: &options{perm: perm, manualRun: runner, deliveryWorkflow: func(context.Context, *lc.Object, string) workflow.SpecView { return view }}}
	mux := http.NewServeMux()
	registerLifecycle(d, mux)
	request := func(path string, body any, code int) []byte {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "/v1/system/lifecycle"+path, bytes.NewReader(raw))
		req.Header.Set(SubjectHeader, `{"user":"test","roles":["global/admin"]}`)
		req = withSubjectSource(req, SubjectSourceSession)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != code {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	q := lc.Request{Operation: "state", System: "app", State: "syncing"}
	var p lc.Plan
	if err := json.Unmarshal(request("", q, 200), &p); err != nil || p.Delivery == nil || len(p.Blockers) > 0 {
		t.Fatal(p, err)
	}
	if got := p.Delivery.Bindings["Workflow/global/task"].Operations; len(got) != 1 || got[0] != "NodeExecuteOps/global/format#check" {
		t.Fatal("missing reviewed operation", got)
	}
	q.Confirm = p.Digest
	view.Agent = "revised"
	request("", q, 409)
	q.Confirm = ""
	_ = json.Unmarshal(request("", q, 200), &p)
	q.Confirm = p.Digest
	_ = json.Unmarshal(request("", q, 200), &p)
	request("/advance", stepRequest{Ref: p.Receipt, Step: 0, Revision: 2}, 200)
	if runner.calls != 1 || runner.rec.Delivery == nil || runner.rec.Delivery.Unit.Name != "accounts" || runner.rec.Delivery.Digest != p.Delivery.Digest {
		t.Fatalf("%+v", runner)
	}
	row := workflow.RunRecord{Run: 37, Status: workflow.RunSuspended, Involved: p.Receipt, Workflow: "task", WorkflowScope: "global", Delivery: runner.rec.Delivery, DedupKey: runner.rec.DedupKey}
	runs.st.Runs = []workflow.RunRecord{row}
	stored := func() (lc.Plan, int64) {
		o, e := r.Get(ctx, "ChangePlan", "app", strings.Split(p.Receipt, "/")[2])
		if e != nil {
			t.Fatal(e)
		}
		v, e := lc.ReadPlan(o)
		if e != nil {
			t.Fatal(e)
		}
		return v, o.ResourceVersion
	}
	current, rv := stored()
	current.Stages[0].State = "Dispatching"
	current.Stages[0].Run = 0
	rv, _, err = r.Write(ctx, current.Record("app", rv), "test", "")
	if err != nil {
		t.Fatal(err)
	}
	request("/advance", stepRequest{Ref: p.Receipt, Step: 0, Revision: rv}, 200)
	current, _ = stored()
	if runner.calls != 1 || current.Stages[0].Run != 37 {
		t.Fatal("dispatched twice", current)
	}
	l := &systemLifecycle{deps: d}
	view.Agent = "next"
	_, rv = stored()
	if _, err := l.progress(ctx, nil, stepRequest{Ref: p.Receipt, Step: 0, Revision: rv}); err != nil {
		t.Fatal(err)
	}
	current, _ = stored()
	if len(current.Loop.PendingDiff) == 0 || current.Stages[0].State != "Running" {
		t.Fatal("out-of-band input change lost while waiting for worker", current)
	}
	g, err := l.graph(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := l.planInput(ctx, g, eventbus.Event{Involved: "Workflow/global/task", Ref: "revision-2"}); got != p.Receipt {
		t.Fatal(got)
	}
	current, _ = stored()
	if len(current.Loop.PendingDiff) == 0 || len(current.Loop.Pending) == 0 || current.Delivery.Digest != p.Delivery.Digest {
		t.Fatal(current)
	}
}

func TestDeliveryStageRequiresItsOwnMachineReceipt(t *testing.T) {
	unit := delivery.Unit{Name: "accounts", Repo: "app", WritePaths: []string{"user/"}}
	a := &delivery.Assignment{Unit: unit, Digest: "inputs", Stage: "development"}
	row := workflow.RunRecord{Run: 37, Involved: "ChangePlan/app/plan", Delivery: a, Status: workflow.RunConverged}
	w := workflow.WorkerReport{Run: 37, Plan: row.Involved, Attempt: "try", Node: "work", Session: "s", Process: "exited", WorkspaceLock: "released"}
	row.Worker = &w
	writes := delivery.WriteSet{Repo: unit.Repo, InputDigest: a.Digest, Paths: []string{"user/test.go"}}
	check := func(want bool) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"sessionId": "s", "attempt": "try", "status": "completed", "decision": "advance", "worker": w, "writeSet": writes})
		row.NodeArtifacts = []workflow.NodeArtifact{{Kind: "AgentSessionReceipt", Node: "work", Summary: string(b)}}
		if got := verifiedDeliveryStage(row, row.Involved, a); got != want {
			t.Fatal("stage result", got, string(b))
		}
	}
	check(true)
	w.WorkspaceLock = "held"
	check(false)
	w.WorkspaceLock = "released"
	w.Attempt = "previous"
	check(false)
	w.Attempt = "try"
	writes.Paths = []string{"other/file.go"}
	check(false)
}
