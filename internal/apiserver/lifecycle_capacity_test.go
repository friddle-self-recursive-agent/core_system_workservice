package apiserver

import (
	"fmt"
	"testing"

	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestGroupCapacityWaitsBeforeClaim(t *testing.T) {
	sch, err := scheme.Load(setup.DefaultScheme())
	if err != nil {
		t.Fatal(err)
	}
	sch.EnableDocuments()
	sch.EnableLifecycle()
	sessionpolicy.Register(sch)
	repo, err := repository.OpenSQLite(t.TempDir()+"/docs.db", sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	ctx := repository.WithDocumentAccess(t.Context(), "test", func(_, a string) bool { return true })
	write := func(obj *lc.Object) int64 {
		t.Helper()
		rv, _, e := repo.Write(ctx, obj, "test", "")
		if e != nil {
			t.Fatal(e)
		}
		return rv
	}
	write(lc.Body("RuleScheme", "global", "workflow_run_policy", lc.Map{"systemLimits": []lc.Map{{"system": "example", "maxConcurrent": 5}}}, nil, 0))
	write(lc.Body("ServiceDesc", "example", "example", lc.Map{"goalRef": "example/docs/goal.md", "descRef": "example/docs/desc.md"}, nil, 0))
	write(lc.Body("ServiceDesc", "another", "another", lc.Map{"goalRef": "another/docs/goal.md", "descRef": "another/docs/desc.md"}, nil, 0))
	wf := write(lc.Body("Workflow", "global", "shared", lc.Map{"enabled": true}, nil, 0))
	var q stepRequest
	var first lc.Plan
	var rv int64
	for i := 0; i < 8; i++ {
		n := fmt.Sprintf("service-%d", i)
		group := "example"
		if i == 6 {
			group = "another"
		}
		write(lc.Body("ServiceDesc", n, n, lc.Map{"initialState": "design", "parent": group}, nil, 0))
		s := lc.Stage{Kind: "development", System: n, Workflow: "Workflow/global/shared", WorkflowRevision: wf, State: "Running", Run: int64(80 + i)}
		if i == 4 {
			s.State = "Dispatching"
			s.Run = 0
		}
		if i == 5 {
			s.State = "AwaitingApproval"
			s.Run = 0
			s.PreapprovedBy = "reviewer"
		}
		if i == 7 {
			s.State = "AwaitingEvidence"
		}
		plan := lc.Plan{Digest: lc.Hash(n), Phase: "Running", Operation: "state", Target: n, Systems: []string{n}, Loop: &lc.SystemLoop{State: "syncing", System: n, Sequence: 1, Mode: "human", Level: 1}, Stages: []lc.Stage{s}}
		if i == 5 {
			plan.Phase = "NeedsReview"
		}
		obj := plan.Record(n, 0)
		rev := write(obj)
		if i == 0 {
			first = plan
			rv = rev
		}
		if i == 5 {
			q = stepRequest{Ref: lc.ID(obj), Revision: rev}
		}
	}
	runner := &fakeManualRun{out: workflow.StartOutcome{Accepted: true, RunID: 99}}
	d := &deps{sch: sch, objects: repo, runs: &w7refRuns{}, o: &options{perm: permission.NewLoadedSystem(), manualRun: runner}}
	advance := func() lc.Stage {
		// A new lifecycle object simulates the loss of all in-memory slots.
		_, err := (&systemLifecycle{deps: d}).progress(ctx, nil, q)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := repo.List(ctx, "ChangePlan", "service-5")
		if err != nil || len(rows) != 1 {
			t.Fatal(err, len(rows))
		}
		q.Revision = rows[0].ResourceVersion
		plan, err := lc.ReadPlan(rows[0])
		if err != nil {
			t.Fatal(err)
		}
		return plan.Stages[0]
	}
	s := advance()
	if s.WaitingFor != "system_capacity/example" || s.Run != 0 || s.PreapprovedBy != "reviewer" || runner.calls != 0 {
		t.Fatal(s, runner.calls)
	}
	last := q.Revision
	advance()
	if q.Revision != last {
		t.Fatal("duplicate queue write")
	}
	first.Stages[0].State = "Succeeded"
	first.Finish("insync", "")
	write(first.Record("service-0", rv))
	s = advance()
	if s.WaitingFor != "" || s.Run != 99 || runner.calls != 1 || s.ApprovedBy != "reviewer" {
		t.Fatal(s, runner.calls)
	}
}

func TestAdmissionRefusalProjection(t *testing.T) {
	const attempt = "2025-04-01T01:02:03Z"
	const session = "worker-lock-check-123"
	r := workflow.RunRecord{Run: 7, Status: workflow.RunFailed, Involved: "ChangePlan/example/v1", Phase: "Preparing",
		History:       []workflow.HistoryRow{{On: workflow.EdgeAgentCLISpawn, To: "Preparing", At: attempt}, {On: workflow.EdgeAgentCLIError, To: "Preparing", SessionID: session}, {On: workflow.EdgeAgentCLITimeout, To: "Preparing", Note: "timeout"}},
		NodeArtifacts: []workflow.NodeArtifact{{Phase: "Preparing", Node: "check", Role: "session", Kind: "AgentSessionReceipt", Attempt: attempt, Name: "check:" + session, Summary: `{"attempt":"2025-04-01T01:02:03Z","sessionId":"worker-lock-check-123","status":"failed","decision":"blocked","summary":"example system paused"}`}}}
	item := map[string]any{}
	projectFailure(item, r)
	if item["failureEdge"] != workflow.EdgeQueueRejected || failureClusterOf(r, nil) != workflow.EdgeQueueRejected {
		t.Fatal(item)
	}
	runs := &w7refRuns{}
	runs.st.Runs = []workflow.RunRecord{r}
	l := &systemLifecycle{deps: &deps{runs: runs, o: &options{}}}
	g := &lc.Graph{Systems: []lc.System{{Name: "example", SystemStatus: lc.SystemStatus{Receipt: r.Involved, PlanPhase: "Failed"}}},
		Plans: []lc.PlanEntry{{Plan: lc.Plan{Loop: &lc.SystemLoop{System: "example"}, Receipt: r.Involved, Stages: []lc.Stage{{Run: r.Run, State: "Failed"}}}}}}
	l.projectQueueRejections(g)
	if g.Systems[0].Reason == "" || g.Systems[0].Reason != g.Plans[0].Loop.Reason || r.History[2].Note != "timeout" {
		t.Fatal(g.Systems)
	}
}
