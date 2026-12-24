package apiserver

import (
	"context"
	"testing"
	"time"

	aq "github.com/friddle-self-recursive-agent/core_system_workservice/internal/agentquestions"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// A controller upgrade must change a legacy Running record even if the question
// already exists and its displayed reason has not changed.
func TestSystemLoopWaitingAfterRestart(t *testing.T) {
	for _, want := range []string{lc.AwaitingRecovery, lc.AwaitingEvidence} {
		t.Run(want, func(t *testing.T) {
			sch, err := scheme.Load(setup.DefaultScheme())
			if err != nil {
				t.Fatal(err)
			}
			sch.EnableDocuments()
			sch.EnableLifecycle()
			repo, err := repository.OpenSQLite(t.TempDir()+"/docs.db", sch, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			defer repo.Close()
			ctx := repository.WithDocumentAccess(context.Background(), "test", func(_, a string) bool { return true })
			p := lc.Plan{Digest: lc.Hash("example"), Phase: "Running", Operation: "state", Target: "ServiceDesc/app/app", Systems: []string{"app"},
				Loop:   &lc.SystemLoop{State: "syncing", System: "app", Sequence: 1, Mode: "auto", Pending: map[string]string{"Doc/app/new": "2"}},
				Stages: []lc.Stage{{System: "app", Kind: "development", State: "Succeeded", Run: 4}, {System: "app", Kind: "verification", State: "Running", Run: 5, Workflow: "Workflow/global/check"}}}
			p.Receipt = lc.ID(p.Record("app", 0))
			now := time.Now().UTC()
			row := workflow.RunRecord{Run: 5, Workflow: "check", WorkflowScope: "global", Phase: "Checking", Involved: p.Receipt, Status: workflow.RunFailed,
				DedupKey: "change:" + p.Digest + ":1:0", Nodes: []workflow.NodeView{{Name: "review", Phase: "Checking", Unit: "agent", Provider: workflow.ProviderOpenAICLI}},
				History: []workflow.HistoryRow{{From: "Checking", To: "Checking", On: workflow.EdgeAgentCLISpawn, At: now.Add(-time.Minute).Format(time.RFC3339Nano)}, {From: "Checking", To: "Checking", On: "system-agent-exited", At: now.Format(time.RFC3339Nano)}}}
			if want == lc.AwaitingEvidence {
				row.PlanInputs = &delivery.Bindings{}
			}
			runs := &w7refRuns{st: workflow.RunState{Runs: []workflow.RunRecord{row}}}
			questions := t.TempDir()
			runner := &fakeManualRun{}
			newController := func() *systemLifecycle {
				return &systemLifecycle{deps: &deps{objects: repo, sch: sch, runs: runs, o: &options{agentQuestions: aq.New(questions), manualRun: runner}}}
			}
			prior, err := newController().judge(p, 1, row)
			if err != nil || prior.reason == "" {
				t.Fatalf("seed decision: %+v, %v", prior, err)
			}
			p.Loop.Reason = prior.reason
			for _, obj := range []*lc.Object{lc.Body("ServiceDesc", "app", "app", lc.Map{"initialState": "design"}, nil, 0), p.Record("app", 0)} {
				if _, _, err = repo.Write(ctx, obj, "test", ""); err != nil {
					t.Fatal(err)
				}
			}
			l := newController()
			var rev int64
			for i := 0; i < 2; i++ {
				if err = l.reconcile(ctx); err != nil {
					t.Fatal(err)
				}
				state, e := lc.Statuses(ctx, repo)
				s := state["app"]
				if e != nil || s.State != "syncing" || s.StageKind != "verification" || s.StageRun != 5 || s.StageState != want || s.PlanPhase != want || s.Receipt != p.Receipt || runner.calls != 0 {
					t.Fatalf("unexpected projection: %+v, %v, dispatches %d", s, e, runner.calls)
				}
				obj, e := repo.Get(ctx, "ChangePlan", "app", "change-"+p.Digest[:24])
				if e != nil || i > 0 && rev != obj.ResourceVersion {
					t.Fatal("repeated poll changed plan", e)
				}
				rev = obj.ResourceVersion
				current, e := lc.ReadPlan(obj)
				if e != nil || len(current.Loop.Pending) != 1 || current.Loop.Reason != prior.reason {
					t.Fatal("lost queued change or recovery detail", e)
				}
			}
			qs := l.o.agentQuestions.Pending(0)
			if want == lc.AwaitingEvidence {
				if len(qs) != 0 {
					t.Fatal("asked before evidence")
				}
				return
			}
			if len(qs) != 1 {
				t.Fatal("missing or duplicate question", len(qs))
			}
			if _, err := l.o.agentQuestions.SettleBy(qs[0].CallID, []aq.AnswerItem{{ID: "recovery", Selected: []string{stopPlan}}}, "admin"); err != nil {
				t.Fatal(err)
			}
			if err = l.reconcile(ctx); err != nil {
				t.Fatal(err)
			}
			state, err := lc.Statuses(ctx, repo)
			if err != nil || state["app"].State != "outofsync" || state["app"].PlanPhase != "Failed" || runner.calls != 0 {
				t.Fatal("recovery answer lost", state["app"], err)
			}
		})
	}
}

func TestRecoveryRetainsDeliveryLease(t *testing.T) {
	for _, state := range []string{lc.AwaitingRecovery, lc.AwaitingEvidence} {
		p := lc.Plan{Phase: "Superseded", Stages: []lc.Stage{{Unit: "demo", State: state}}}
		if unitReleased(p, "demo") {
			t.Fatal("lease lost during", state)
		}
	}
}
