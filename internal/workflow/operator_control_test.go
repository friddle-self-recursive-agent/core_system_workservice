package workflow

import (
	"errors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"

	"testing"
	"time"
)

type controlRunner chan RunRecord

func (c controlRunner) RunNode(run RunRecord, _ NodeView) { c <- run }
func (c controlRunner) next(t *testing.T) RunRecord {
	t.Helper()
	select {
	case run := <-c:
		return run
	case <-time.After(2 * time.Second):
		t.Fatal("no dispatch")
		return RunRecord{}
	}
}

func controlOptions(c controlRunner) *RunOptions {
	return &RunOptions{NodeExecuteRunner: c, Specs: SpecFunc(func(string) SpecView {
		return SpecView{Phases: []string{"Idle", "A", "B", "Reporting"},
			Transitions: []TransitionRow{{From: "Idle", On: EdgeAdvance, To: "A"}, {From: "A", On: "pass", To: "B"}, {From: "B", On: EdgeAdvance, To: "Reporting"}},
			Nodes:       []NodeView{{Phase: "A", Name: "check", Unit: "nodeExecute"}, {Phase: "B", Name: "apply", Unit: "nodeExecute"}}}
	})}
}

func controlStart(r *RunLog, fork bool) StartOutcome {
	rec := TriggerRecord{Route: "workflows/mc", Type: "ManualRun", Source: "manual", ReceivedAt: time.Now(), DedupKey: "manual-mc"}
	if fork {
		rec.QueueFork = true
		rec.ReplayOf = 9
		rec.Actor = "reviewer"
		rec.DedupKey = "replay:mc:9"
		rec.ForkRequest = "review the design"
	}
	return r.StartRunOutcome(rec, mcExecBind)
}

func TestOperatorPauseReceiptAndRestart(t *testing.T) {
	runner := make(controlRunner, 5)
	opts := controlOptions(runner)
	opts.Store = newTestStore(t)
	r := NewRunLog(opts)
	id := controlStart(r, false).RunID
	a := runner.next(t)
	if out := r.ControlRun(id, "pause", RunSuspended, "user"); !out.Applied || out.Status != RunPaused {
		t.Fatal(out)
	}
	if r.ControlRun(id, "pause", "", "user").Applied || r.ManualResume(id, "skip", "user", "").Applied {
		t.Fatal("duplicate or bypass")
	}
	r.CompleteNodeExecution(a, "done", true, "pass", nil)
	r.Advance()
	run, _ := r.RunOf(id)
	if run.Status != RunPaused || run.Phase != "B" || len(runner) != 0 {
		t.Fatalf("unexpected landing %s %s", run.Status, run.Phase)
	}
	r = NewRunLog(opts)
	if r.State().Runs[0].Status != RunPaused || r.Advance() != 0 {
		t.Fatal("pause lost at restart")
	}
	if out := r.ControlRun(id, "resume", RunPaused, "user"); !out.Applied {
		t.Fatal(out)
	}
	b := runner.next(t)
	if b.Run != id || b.Phase != "B" || len(b.Interventions) != 2 || b.Interventions[1].Actor != "user" {
		t.Fatal("did not resume selected branch")
	}
	if r.ControlRun(id, "resume", RunPaused, "user").Applied {
		t.Fatal("duplicate resume")
	}
}
func TestOperatorFailedRetryRejectsOldAttempt(t *testing.T) {
	runner := make(controlRunner, 5)
	opts := controlOptions(runner)
	opts.Store = newTestStore(t)
	r := NewRunLog(opts)
	id := controlStart(r, false).RunID
	old := runner.next(t)
	r.CompleteNodeExecution(old, "failure", true, "unsupported", nil)
	if r.State().Runs[0].Status != RunFailed {
		t.Fatal("expected failed")
	}
	r.ring = nil // exercise recovery beyond the in-memory history window
	if out := r.ControlRun(id, "resume", RunFailed, "user"); !out.Applied {
		t.Fatal(out)
	}
	next := runner.next(t)
	if next.Run != id || next.Phase != "A" || lastNodeExecuteDispatch(next) == lastNodeExecuteDispatch(old) {
		t.Fatal("retry did not get a fresh dispatch")
	}
	r.CompleteNodeExecution(old, "late", true, "pass", nil)
	if r.State().Runs[0].Phase != "A" {
		t.Fatal("stale receipt changed phase")
	}
	r.CompleteNodeExecution(next, "new", true, "pass", nil)
	if runner.next(t).Phase != "B" {
		t.Fatal("latest receipt not accepted")
	}
}
func TestOperatorQueueSurvivesRestartAndPause(t *testing.T) {
	runner := make(controlRunner, 4)
	opts := controlOptions(runner)
	opts.Store = newTestStore(t)
	r := NewRunLog(opts)
	out := controlStart(r, true)
	if !out.Accepted || controlStart(r, true).Accepted {
		t.Fatalf("queue admission %+v", out)
	}
	queued := r.State().Runs[0]
	if queued.Status != RunQueued || queued.ReplayOf != 9 || queued.Phase != "Idle" || len(queued.History) != 2 || queued.History[1].On != "chat-request" || len(runner) != 0 {
		t.Fatal("fork did not remain queued")
	}
	if !r.ControlRun(out.RunID, "pause", RunQueued, "user").Applied {
		t.Fatal("pause queued")
	}
	r = NewRunLog(opts)
	if r.Advance() != 0 || len(runner) != 0 {
		t.Fatal("started while paused")
	}
	if back := r.ControlRun(out.RunID, "resume", RunPaused, "user"); back.Status != RunQueued {
		t.Fatal(back)
	}
	r = NewRunLog(opts)
	if len(runner) != 0 || r.Advance() != 1 {
		t.Fatal("did not dequeue on next advance")
	}
	a := runner.next(t)
	if a.Phase != "A" || a.Run != out.RunID || a.History[0].On != EdgeForkQueued || r.Advance() != 0 {
		t.Fatal("queue not dispatched exactly once")
	}
}
func TestOperatorRejectedApprovalReturnsToGate(t *testing.T) {
	r := NewRunLog(nil)
	gate := string(AwaitingApproval)
	r.ring = []RunRecord{{Run: 3, Status: RunFailed, Phase: string(Failed), Phases: []string{"Idle", gate, string(Failed)}, History: []HistoryRow{{From: gate, To: string(Failed), On: "ApprovalRejected"}}}}
	if out := r.ControlRun(3, "resume", RunFailed, "user"); !out.Applied || out.Status != RunSuspended || r.ring[0].Phase != gate {
		t.Fatal(out)
	}
	if r.ManualResume(3, "skip", "user", "").Applied {
		t.Fatal("approval was bypassed")
	}
}

type rejectedControlStore struct{ runtimestore.Store }

func (rejectedControlStore) AppendRun(runtimestore.RunRow) error { return errors.New("unavailable") }

func TestOperatorRefusesUnpersistedTransitions(t *testing.T) {
	runner := make(controlRunner, 4)
	opts := controlOptions(runner)
	opts.Store = rejectedControlStore{newTestStore(t)}
	r := NewRunLog(opts)
	if controlStart(r, true).Accepted || len(r.State().Runs) > 0 {
		t.Fatal("accepted undurable queue entry")
	}
	r.ring = []RunRecord{{Run: 2, Workflow: "mc", Status: RunFailed, Phase: "A", Phases: []string{"A"}, Nodes: []NodeView{{Name: "work", Phase: "A", Unit: "nodeExecute"}}}}
	if r.ControlRun(2, "resume", RunFailed, "user").Applied || r.ring[0].Status != RunFailed || len(r.ring[0].History) != 0 || len(runner) > 0 {
		t.Fatal("unpersisted retry escaped")
	}
}

func TestOperatorPausedWorkerRestartsOnlyOnResume(t *testing.T) {
	runner := make(controlRunner, 4)
	opts := controlOptions(runner)
	opts.Store = newTestStore(t)
	r := NewRunLog(opts)
	id := controlStart(r, false).RunID
	original := runner.next(t)
	if !r.ControlRun(id, "pause", RunSuspended, "user").Applied {
		t.Fatal("pause")
	}
	r = NewRunLog(opts)
	if r.State().Runs[0].Status != RunPaused || len(runner) != 0 {
		t.Fatal("startup dispatched paused attempt")
	}
	if !r.ControlRun(id, "resume", RunPaused, "user").Applied {
		t.Fatal("resume")
	}
	if next := runner.next(t); next.Run != id || next.Phase != original.Phase || DispatchID(next) == DispatchID(original) {
		t.Fatal("no fresh attempt")
	}
}

func TestOperatorRetryKeepsBoundInput(t *testing.T) {
	run := RunRecord{Phase: "B", History: []HistoryRow{
		{From: "A", To: "B", Bindings: map[string]string{"plan": "result"}},
		{From: "B", To: "B", On: EdgeOpsRun},
		{From: "B", To: "Failed", On: "blocked"},
		{From: "Failed", To: "Failed", On: EdgeAdvance},
		{From: "Failed", To: "B", On: EdgeRetryFailed},
		{From: "B", To: "B", On: EdgeOpsRun},
	}, NodeArtifacts: []NodeArtifact{{Kind: "NodeResult", Name: "result", Phase: "A", Summary: `{"id":7}`}}}
	if value, ok := run.BoundInput("plan"); !ok || string(value) != `{"id":7}` {
		t.Fatalf("lost handoff %s", value)
	}
	run.History[2].From = "C"
	if _, ok := run.BoundInput("plan"); ok {
		t.Fatal("borrowed another phase's input")
	}
}
