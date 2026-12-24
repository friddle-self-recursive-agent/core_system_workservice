package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/nodeexecute"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestDesignLoopLifecycle(t *testing.T)         { testVerificationLifecycle(t, true) }
func TestAutomaticVerificationRepair(t *testing.T) { testVerificationLifecycle(t, false) }
func testVerificationLifecycle(t *testing.T, cycle bool) {
	sch, err := scheme.Load(setup.DefaultScheme())
	if err != nil {
		t.Fatal(err)
	}
	sch.EnableDocuments()
	sch.EnableLifecycle()
	r, err := repository.OpenSQLite(t.TempDir()+"/docs.db", sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ctx := repository.WithDocumentAccess(context.Background(), "test", func(_, a string) bool { return true })
	templates, err := setup.BuiltinWorkflowSpecs()
	if err != nil {
		t.Fatal(err)
	}
	template := templates[nodeexecute.DesignLoop]
	loop := lc.Body("Workflow", "global", nodeexecute.DesignLoop, template, nil, 0)
	if err = workflow.ValidateDecl(loop.Content, sch); err != nil {
		t.Fatal(err)
	}
	node := lc.Body("NodeExecuteOps", "global", nodeexecute.DesignLoop, lc.Map{"name": nodeexecute.DesignLoop, "ops": []string{"reconcile", "simulate"}, "implementation": lc.Map{"type": "builtin"}}, nil, 0)
	objs := []*lc.Object{node, loop, lc.Body("ServiceDesc", "app", "app", lc.Map{"initialState": "design", "schemeRef": "default"}, nil, 0),
		lc.Body("Workflow", "global", "task", lc.Map{"enabled": true}, nil, 0),
		lc.Body("SystemScheme", "app", "default", lc.Map{"workflows": lc.Map{"development": "Workflow/global/task", "verification": "Workflow/global/task"}}, nil, 0),
		lc.Body("ChangeScheme", "app", "code", lc.Map{"triggers": []string{"SystemChannel"}, "stages": []string{"development", "verification"}}, nil, 0)}
	for _, obj := range objs {
		if _, _, e := r.Write(ctx, obj, "test", ""); e != nil {
			t.Fatal(e)
		}
	}
	toggle := func(on bool) {
		o, err := r.Get(ctx, "Workflow", "global", nodeexecute.DesignLoop)
		if err != nil {
			t.Fatal(err)
		}
		template["enabled"] = on
		if _, _, err := r.Write(ctx, lc.Body(o.Kind, o.Scope, o.Name, template, nil, o.ResourceVersion), "test", ""); err != nil {
			t.Fatal(err)
		}
	}
	perm := permission.NewLoadedSystem()
	runner := &fakeManualRun{}
	runs := &w7refRuns{}
	engine := nodeexecute.NewRunner("")
	d := &deps{sch: sch, objects: r, applier: &apply.Engine{Sch: sch, Repo: r}, runs: runs, publisher: &eventpub.Publisher{Sch: sch, Bus: eventbus.NewBus(nil)}, o: &options{perm: perm, manualRun: runner, designRunner: engine, lifecycleCtx: ctx}}
	l := &systemLifecycle{deps: d}
	l.registerDesignLoop()
	q := lc.Request{Operation: "state", System: "app", State: "syncing", DesignLoop: &lc.DesignRequest{Checks: []string{"login"}}}
	request := func() (lc.Plan, error) {
		raw, _ := json.Marshal(q)
		req := httptest.NewRequest("POST", "/v1/system/lifecycle", bytes.NewReader(raw))
		req.Header.Set(SubjectHeader, `{"user":"test","roles":["global/admin"]}`)
		return l.run(withSubjectSource(req, SubjectSourceSession), q)
	}
	if !cycle {
		q.DesignLoop = nil
	}
	if _, err = request(); cycle && (err == nil || !strings.Contains(err.Error(), "启用")) {
		t.Fatal(err)
	}
	if cycle {
		toggle(true)
	}
	p, err := request()
	if err != nil || len(p.Blockers) > 0 {
		t.Fatal(err, p.Blockers)
	}
	q.Confirm = p.Digest
	if cycle {
		q.DesignLoop.Checks = []string{"changed"}
		if _, err = request(); err == nil {
			t.Fatal("approval did not bind required checks")
		}
		q.DesignLoop.Checks = []string{"login"}
	}
	p, err = request()
	if err != nil {
		t.Fatal(err)
	}
	current := func() lc.Plan {
		states, e := lc.Statuses(ctx, r)
		if e != nil {
			t.Fatal(e)
		}
		k := strings.Split(states["app"].Receipt, "/")
		if len(k) != 3 {
			t.Fatal(states)
		}
		o, e := r.Get(ctx, k[0], k[1], k[2])
		if e != nil {
			t.Fatal(e)
		}
		cur, e := lc.ReadPlan(o)
		if e != nil {
			t.Fatal(e)
		}
		return cur
	}
	var spec nodeexecute.NodeExecuteOps
	if err = repository.DecodeObjectSpec(node.Content, &spec); err != nil {
		t.Fatal(err)
	}
	tick := func(id int64, started int) {
		runs.st.Runs = append(runs.st.Runs, workflow.RunRecord{Run: id, Involved: loopRef, Workflow: nodeexecute.DesignLoop, WorkflowScope: "global", Phase: "Analyzing", Type: "TimerTick", Status: workflow.RunSuspended, SuspendWhy: workflow.SuspendNodeExecute, Nodes: []workflow.NodeView{{Name: "reconcile", NodeExecute: loopNode, Phase: "Analyzing", Op: "reconcile"}}})
		raw := json.RawMessage(fmt.Sprintf(`{"run":%d,"node":"reconcile","workflow":"workflow-design-loop"}`, id))
		res := engine.RunDeclared(ctx, spec, "reconcile", raw)
		var out struct{ Result struct{ Started int } }
		if !res.OK || res.Decision != "advance" || json.Unmarshal(res.Output, &out) != nil || out.Result.Started != started {
			t.Fatalf("bad tick: %s %s", res.Error, res.Output)
		}
	}
	poll := func(calls int) {
		if e := l.reconcile(ctx); e != nil || runner.calls != calls {
			t.Fatalf("calls=%d expected=%d err=%v plan=%+v", runner.calls, calls, e, current())
		}
	}
	run := func(id int64, calls int, v *workflow.VerifyVerdict) {
		runner.out = workflow.StartOutcome{Accepted: true, RunID: id}
		poll(calls)
		rec := runner.rec
		row := workflow.RunRecord{Run: id, Workflow: "task", WorkflowScope: "global", Status: workflow.RunConverged, Involved: rec.Involved, DedupKey: rec.DedupKey, Verify: v}
		if v != nil && !v.OK {
			row.Status = workflow.RunFailed
			v.RejectedAttempt = "2026-01-01T10:00:00Z"
			row.Phase = "Checking"
			row.Nodes = []workflow.NodeView{{Phase: row.Phase, Name: "inspect"}}
			row.History = []workflow.HistoryRow{{To: row.Phase, At: v.RejectedAttempt, On: workflow.EdgeAgentCLISpawn}}
			row.NodeArtifacts = []workflow.NodeArtifact{{Node: "inspect", Phase: row.Phase, Kind: "AgentSessionReceipt", Summary: `{"sessionId":"a","status":"completed","decision":"blocked","attempt":"2026-01-01T10:00:00Z"}`}}
			row.Worker = &workflow.WorkerReport{Node: "inspect", Session: "a", Run: id, Plan: rec.Involved, Attempt: v.RejectedAttempt, Process: "exited", WorkspaceLock: "released"}
		}
		runs.st.Runs = append(runs.st.Runs, row)
		poll(calls)
	}
	if cycle {
		poll(0)
		tick(1, 1)
		tick(2, 0)
		toggle(false)
		poll(0)
		toggle(true)
	}
	run(3, 1, nil)
	run(4, 2, &workflow.VerifyVerdict{ErrorFindings: 1, Findings: []workflow.VerifyFinding{{Rule: "login", Severity: "error"}}})
	retry := current()
	if retry.Loop.ReworkOf != 4 || cycle && (!retry.Loop.Cycle.Waiting || retry.Loop.Cycle.Repairs != 1) || !cycle && (retry.Loop.Cycle != nil || strings.Join(retry.Loop.FailedChecks, ",") != "login") || retry.Receipt == p.Receipt {
		t.Fatal(retry)
	}
	if cycle {
		poll(2)
		tick(5, 1)
	}
	run(6, 3, nil)
	if !strings.Contains(runner.rec.Note, "login") || !strings.Contains(runner.rec.Note, "#4") {
		t.Fatal(runner.rec.Note)
	}
	run(7, 4, &workflow.VerifyVerdict{OK: true, PassChecks: 1, Findings: []workflow.VerifyFinding{{Rule: "login", Severity: "pass"}}})
	if current().Loop.State != "insync" {
		t.Fatal(current())
	}
	if cycle {
		tick(8, 0)
	}
	poll(4)
}

func TestDesignLoopEvidenceFences(t *testing.T) {
	c := &lc.DesignCycle{Checks: []string{"login"}, Limit: 2}
	p := lc.Plan{Receipt: "ChangePlan/app/x", Digest: "ds", Loop: &lc.SystemLoop{Cycle: c}, Stages: []lc.Stage{{Kind: "development", State: "Succeeded", Run: 1}, {Kind: "deployment", State: "Succeeded", Run: 2}, {Kind: "verification", Run: 3, Workflow: "Workflow/app/verify"}}}
	row := workflow.RunRecord{Workflow: "verify", Run: 3, WorkflowScope: "app", Status: workflow.RunConverged, Involved: p.Receipt, DedupKey: "change:ds:2:0", Verify: &workflow.VerifyVerdict{ErrorFindings: 1, Findings: []workflow.VerifyFinding{{Rule: "login", Severity: "error"}}}}
	check := func(want string) {
		t.Helper()
		if got := designOutcome(p, 2, row); got.Action != want {
			t.Fatalf("%s want %s", got.Action, want)
		}
	}
	check("hold")
	c.Redeploy = true
	check("repair")
	c.Repairs = 2
	check("hold")
	c.Repairs = 1
	row.Involved = "ChangePlan/other/another"
	check("hold")
	row.Involved = p.Receipt
	row.Verify = &workflow.VerifyVerdict{OK: true, PassChecks: 1, Findings: []workflow.VerifyFinding{{Rule: "another", Severity: "pass"}}}
	check("hold")
	row.Verify.Findings[0].Rule = "login"
	check("verified")
}
