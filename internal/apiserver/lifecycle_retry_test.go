package apiserver

import (
	"context"
	"testing"
	"time"

	aq "github.com/friddle-self-recursive-agent/core_system_workservice/internal/agentquestions"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func TestSystemLoopWaitsForLaunchRetryBackoff(t *testing.T) {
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
	for _, obj := range []*lc.Object{
		lc.Body("ServiceDesc", "app", "app", lc.Map{"initialState": "design"}, nil, 0),
		lc.Body("Workflow", "global", "develop", lc.Map{"enabled": true}, nil, 0),
	} {
		if _, _, err = repo.Write(ctx, obj, "test", ""); err != nil {
			t.Fatal(err)
		}
	}
	build := func(tag, retryAt string, seq int64) lc.Plan {
		p := lc.Plan{Digest: lc.Hash("retry-" + tag), Phase: schemelib.ChangePhaseNeedsReview, Operation: "state", Target: "ServiceDesc/app/app", Systems: []string{"app"},
			Loop:   &lc.SystemLoop{State: "syncing", System: "app", Sequence: seq, Mode: "auto", Level: 1, LaunchRetries: 1, RetryAt: retryAt},
			Stages: []lc.Stage{{System: "app", Kind: schemelib.StageKindDevelopment, State: schemelib.StageStateAwaitingApproval, Workflow: "Workflow/global/develop", WorkflowRevision: 1}}}
		p.Receipt = lc.ID(p.Record("app", 0))
		if _, _, err = repo.Write(ctx, p.Record("app", 0), "test", ""); err != nil {
			t.Fatal(err)
		}
		return p
	}
	runner := &fakeManualRun{out: workflow.StartOutcome{Accepted: true, RunID: 89}}
	runs := &w7refRuns{st: workflow.RunState{}}
	l := &systemLifecycle{deps: &deps{objects: repo, sch: sch, runs: runs,
		o: &options{agentQuestions: aq.New(t.TempDir()), manualRun: runner, perm: permission.NewLoadedSystem()}}}
	// The replacement round waits out its backoff: the poll sees nothing to do.
	waiting := build("future", time.Now().UTC().Add(time.Hour).Format(time.RFC3339), 1)
	if err = l.reconcile(ctx); err != nil || runner.calls != 0 {
		t.Fatalf("dispatched during backoff: calls=%d err=%v", runner.calls, err)
	}
	if obj, e := repo.Get(ctx, "ChangePlan", "app", "change-"+waiting.Digest[:24]); e != nil || obj.ResourceVersion != 1 {
		t.Fatal("poll wrote the plan while waiting", e)
	}
	// Once the backoff has passed, a plan dispatches normally.
	past := build("past", time.Now().UTC().Add(-time.Minute).Format(time.RFC3339), 2)
	if err = l.reconcile(ctx); err != nil || runner.calls != 1 {
		t.Fatalf("backoff ended without dispatch: calls=%d err=%v", runner.calls, err)
	}
	obj, e := repo.Get(ctx, "ChangePlan", "app", "change-"+past.Digest[:24])
	if e != nil {
		t.Fatal(e)
	}
	if current, e := lc.ReadPlan(obj); e != nil || current.Stages[0].State != schemelib.StageStateRunning || current.Stages[0].Run != 89 {
		t.Fatalf("%+v %v", current.Stages, e)
	}
}
