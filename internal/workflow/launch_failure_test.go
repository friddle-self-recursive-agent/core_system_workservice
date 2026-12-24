package workflow

import (
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
)

func launchFixture() (RunRecord, WorkerReport) {
	r := systemFailure()
	r.PlanInputs = &delivery.Bindings{}
	a := &r.NodeArtifacts[0]
	a.Attempt, a.Kind, a.Role, a.Summary = AttemptID(r), "AgentReport", "error", "exit 1"
	w := WorkerReport{WorkerID: "worker", Run: r.Run, Plan: r.Involved, Node: a.Node, Attempt: a.Attempt, Process: "exited", WorkspaceLock: "released", ObservedAt: time.Now().UTC(), LaunchFailure: &LaunchFailure{FinishedAt: time.Now().UTC().Add(-2 * time.Second), LogSHA256: strings.Repeat("a", 64)}}
	return r, w
}

func TestLaunchFailureRequiresReviewedEvidence(t *testing.T) {
	for name, change := range map[string]func(*RunRecord, *WorkerReport){
		"foreign plan": func(_ *RunRecord, w *WorkerReport) { w.Plan += "b" },
		"old attempt":  func(_ *RunRecord, w *WorkerReport) { w.Attempt = stampNano(time.Now().Add(-time.Hour)) },
		"bad hash":     func(_ *RunRecord, w *WorkerReport) { w.LaunchFailure.LogSHA256 = "invalid" },
		"forged actor": func(_ *RunRecord, w *WorkerReport) { w.LaunchFailure.ReviewedBy = "other" },
		"stale":        func(_ *RunRecord, w *WorkerReport) { w.ObservedAt = time.Now().Add(-time.Hour) },
		"held":         func(_ *RunRecord, w *WorkerReport) { w.WorkspaceLock = "held" },
		"live":         func(_ *RunRecord, w *WorkerReport) { w.Process = "running" },
		"late":         func(_ *RunRecord, w *WorkerReport) { w.LaunchFailure.FinishedAt = time.Now() },
		"bad edge":     func(r *RunRecord, _ *WorkerReport) { r.History[1].On = EdgeAgentCLIResume },
		"receipt": func(r *RunRecord, _ *WorkerReport) {
			r.NodeArtifacts = append(r.NodeArtifacts, systemFailure().NodeArtifacts...)
		},
		"session":       func(r *RunRecord, _ *WorkerReport) { r.SessionID = "known" },
		"missing error": func(r *RunRecord, _ *WorkerReport) { r.NodeArtifacts = nil },
		"unreviewed":    func(r *RunRecord, _ *WorkerReport) { r.PlanInputs = nil },
		"other attempt": func(r *RunRecord, _ *WorkerReport) { r.NodeArtifacts[0].Attempt = "" },
	} {
		t.Run(name, func(t *testing.T) {
			r, w := launchFixture()
			change(&r, &w)
			log := &RunLog{ring: []RunRecord{r}}
			if err := log.ObserveLaunchFailure(w, "admin", nil); err == nil || log.ring[0].Worker != nil {
				t.Fatal("accepted inconsistent evidence")
			}
		})
	}
}

func TestLaunchFailureClosesOnlyForReview(t *testing.T) {
	r, w := launchFixture()
	log := &RunLog{ring: []RunRecord{r}}
	if log.ObserveWorker(w) == nil || log.ObserveLaunchFailure(w, "", nil) == nil {
		t.Fatal("untrusted review")
	}
	for _, status := range []string{SpawnAgentCLIStarted, SpawnAgentCLICompleted} {
		records := []AgentCLISpawnRecord{{Run: r.Run, Workflow: r.Workflow, Phase: r.Phase, Node: w.Node, At: time.Now(), Status: status}}
		if log.ObserveLaunchFailure(w, "admin", records) == nil {
			t.Fatal("conflicting spawn")
		}
	}
	if err := log.ObserveLaunchFailure(w, "admin", nil); err != nil {
		t.Fatal(err)
	}
	w.LaunchFailure.LogSHA256 = ""
	for i := 0; i < 2; i++ {
		row := runFromRow(runToRow(log.ring[0]))
		if i == 1 {
			row.Nodes = row.TraceNodes
		}
		log.ring[0] = row
		exit, ok := PollSystemExit(row, nil)
		if !ok || !exit.LaunchFailed || exit.Blocked || exit.Session != "" || RecoveryReady(row) || row.Worker.LaunchFailure.ReviewedBy != "admin" {
			t.Fatalf("unsafe restart: %+v", exit)
		}
		if done, err := log.CloseSystemExit(row, exit, nil); err != nil || done != (i == 0) || log.ring[0].Status != RunFailed {
			t.Fatal("wrong closure", done, err)
		}
	}
}
