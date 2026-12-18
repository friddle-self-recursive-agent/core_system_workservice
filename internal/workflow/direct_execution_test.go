package workflow

import (
	"testing"
	"time"
)

func TestDirectConnectorExecution(t *testing.T) {
	s := SpecView{Phases: []string{"Idle", "Executing", "Verifying"},
		Transitions: []TransitionRow{{From: "Idle", On: "entry:sub:dev-execute", To: "Executing"}, {From: "Executing", On: "advance", To: "Verifying"}},
		Nodes:       []NodeView{{Name: "developer-system", Phase: "Executing", Unit: "agent", Op: "codex-exec", Provider: ProviderOpenAICLI, Connector: "connectops-codex"}, {Name: "verify", Phase: "Verifying", Unit: "service", Service: "developer-system", Op: "acceptance"}}}
	for _, available := range []bool{true, false} {
		sp := &fakeSpawner{}
		opts := &RunOptions{Specs: SpecFunc(func(string) SpecView { return s }), ServiceSpawns: sp}
		if available {
			opts.ConnectorAgentSpawns = NewAgentCLISpawnLog(nil)
		}
		r := NewRunLog(opts)
		r.StartRun(TriggerRecord{Seq: 1, Type: "sub:dev-execute", Route: "workflows/dev-loop", ReceivedAt: time.Now(), Involved: "Repository/global/core_system_workservice#450"}, ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"})
		r.Advance()
		got := r.State().Runs[0]
		if got.Phase != "Executing" || len(sp.seen) > 0 || available && (got.Status != RunSuspended || got.SuspendWhy != SuspendAgentCLI) || !available && got.Status != RunFailed {
			t.Fatalf("available %v, status %s phase %s hist %v", available, got.Status, got.Phase, got.History)
		}
	}
}

func TestVerificationBlockedCannotConverge(t *testing.T) {
	for _, declared := range []bool{false, true} {
		runs, run := newVerifyChainRun(t)
		runs.ServiceSignal(TriggerRecord{Type: SignalServiceDone, TargetRun: run.Run, Decision: "advance"}, "develop")
		if declared {
			runs.mu.Lock()
			runs.ring[0].Transitions = append(runs.ring[0].Transitions, TransitionRow{From: "Verifying", On: "blocked", To: "Executing"})
			runs.mu.Unlock()
		}
		runs.ServiceSignal(TriggerRecord{Type: SignalServiceDone, TargetRun: run.Run, Decision: "blocked"}, "verification")
		runs.Advance()
		got := runs.State().Runs[0]
		if declared {
			if got.Phase != "Executing" || got.Status != RunSuspended {
				t.Fatalf("declared route missing %s/%s", got.Phase, got.Status)
			}
		} else if got.Status != RunFailed || got.Verify == nil || got.Verify.OK || got.Phase != "Verifying" {
			t.Fatalf("blocked accepted: %s/%s", got.Phase, got.Status)
		}
	}
}
