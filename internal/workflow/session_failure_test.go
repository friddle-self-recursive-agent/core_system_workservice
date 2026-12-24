package workflow

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
)

func sessionFailureFixture() (RunRecord, WorkerReport, []AgentCLISpawnRecord) {
	r := systemFailure()
	r.PlanInputs = &delivery.Bindings{}
	r.SessionID = "failed-session"
	start := AttemptID(r)
	now := time.Now().UTC()
	w := WorkerReport{WorkerID: "executor", Run: r.Run, Plan: r.Involved, Node: "publish", Attempt: start, Session: r.SessionID,
		Process: "exited", WorkspaceLock: "released", ObservedAt: now,
		SessionFailure: &FailureReview{LogSHA256: strings.Repeat("ab", 32), FinishedAt: now.Add(-2 * time.Second)}}
	r.History[len(r.History)-1].SessionID = w.Session
	a := &r.NodeArtifacts[0]
	a.Attempt, a.Role = start, "session"
	a.Summary = fmt.Sprintf(`{"attempt":%q,"status":"failed","decision":"blocked","sessionId":%q}`, start, w.Session)
	r.RawSessions = []RawSessionRef{{Attempt: start, SessionID: w.Session, Phase: r.Phase, Node: w.Node, DocKind: "SessionLog", DocScope: "global", DocName: "raw", Bytes: 111, CapturedAt: a.At}}
	r.NodeArtifacts = append(r.NodeArtifacts,
		NodeArtifact{Phase: r.Phase, Node: w.Node, Kind: "SessionLog", Role: "raw-session", Name: "raw", Scope: "global", At: a.At},
		NodeArtifact{Phase: r.Phase, Node: w.Node, Attempt: start, Kind: "AgentReport", Role: "report", Summary: "admission denied", At: a.At},
		NodeArtifact{Phase: r.Phase, Node: w.Node, Attempt: start, Kind: "AgentReport", Role: "error", Summary: "invocation failed", At: a.At})
	spawns := []AgentCLISpawnRecord{{Run: r.Run, Workflow: r.Workflow, Phase: r.Phase, Node: w.Node, Status: SpawnAgentCLIFailed, Session: w.Session, At: now.Add(-2500 * time.Millisecond)}}
	return r, w, spawns
}

func TestSessionFailureReviewRejectsUncertainOrConflictingReports(t *testing.T) {
	for _, name := range []string{"started", "other session", "no spawn", "duplicate spawn", "wrong run", "retry", "bad digest", "placeholder", "late", "held", "running", "prior observation", "no raw", "wrong raw", "missing error", "duplicate receipt", "successful receipt", "delivered", "node result", "forged reviewer", "mixed", "stale", "foreign plan", "wrong node", "changed session", "no reviewed inputs"} {
		t.Run(name, func(t *testing.T) {
			r, w, records := sessionFailureFixture()
			switch name {
			case "started":
				records[0].Status = SpawnAgentCLIStarted
			case "other session":
				records[0].Session = "other"
			case "no spawn":
				records = nil
			case "duplicate spawn":
				records = append(records, records[0])
			case "wrong run":
				w.Run++
			case "retry":
				r.History = append(r.History, HistoryRow{From: r.Phase, To: r.Phase, On: EdgeAgentCLIRetry, At: stampNano(time.Now())})
			case "bad digest":
				w.SessionFailure.LogSHA256 = "invalid"
			case "placeholder":
				w.SessionFailure.LogSHA256 = strings.Repeat("0", 64)
			case "late":
				w.SessionFailure.FinishedAt = time.Now().UTC()
			case "held":
				w.WorkspaceLock = "held"
			case "running":
				w.Process = "running"
			case "prior observation":
				prev := w
				prev.SessionFailure = nil
				prev.Process = "running"
				r.Worker = &prev
			case "no raw":
				r.RawSessions = nil
			case "wrong raw":
				r.RawSessions[0].Attempt = "old"
			case "missing error":
				r.NodeArtifacts = r.NodeArtifacts[:3]
			case "duplicate receipt":
				r.NodeArtifacts = append(r.NodeArtifacts, r.NodeArtifacts[0])
			case "successful receipt":
				r.NodeArtifacts[0].Summary = strings.Replace(r.NodeArtifacts[0].Summary, `"failed"`, `"completed"`, 1)
			case "delivered":
				r.NodeArtifacts[0].Summary = strings.TrimSuffix(r.NodeArtifacts[0].Summary, "}") + `,"delivery":{}}`
			case "node result":
				r.NodeArtifacts = append(r.NodeArtifacts, NodeArtifact{Phase: r.Phase, Node: w.Node, Attempt: w.Attempt, Kind: "NodeResult", At: r.NodeArtifacts[0].At})
			case "forged reviewer":
				w.SessionFailure.ReviewedBy = "another"
			case "mixed":
				w.LaunchFailure = w.SessionFailure
			case "stale":
				w.ObservedAt = w.ObservedAt.Add(-11 * time.Minute)
			case "foreign plan":
				w.Plan = "ChangePlan/other/a"
			case "wrong node":
				w.Node = "other"
			case "changed session":
				r.SessionID = "other"
			case "no reviewed inputs":
				r.PlanInputs = nil
			}
			log := &RunLog{ring: []RunRecord{r}}
			if err := log.ObserveSessionFailure(w, "admin", records); err == nil || log.ring[0].Worker != r.Worker {
				t.Fatal("unsafe acceptance")
			}
		})
	}
}

func TestSessionFailureOnlyOpensReview(t *testing.T) {
	r, w, records := sessionFailureFixture()
	log := &RunLog{ring: []RunRecord{r}}
	if log.ObserveWorker(w) == nil || log.ObserveLaunchFailure(w, "admin", records) == nil || log.ObserveSessionFailure(w, "", records) == nil {
		t.Fatal("untrusted review")
	}
	for i := 0; i < 2; i++ {
		if err := log.ObserveSessionFailure(w, "admin", records); err != nil {
			t.Fatal(err)
		}
	}
	other := w
	other.SessionFailure = nil
	if log.ObserveWorker(other) == nil {
		t.Fatal("lost review restriction")
	}
	w.SessionFailure.LogSHA256 = ""
	for i := 0; i < 2; i++ {
		row := runFromRow(runToRow(log.ring[0]))
		row.Nodes = row.TraceNodes
		log.ring[0] = row
		exit, ok := PollSystemExit(row, nil)
		if !ok || !exit.SessionReviewed || exit.Blocked || exit.LaunchFailed || exit.Session != r.SessionID ||
			RecoveryReady(row) || row.Worker.SessionFailure.ReviewedBy != "admin" {
			t.Fatalf("unexpected exit %+v", exit)
		}
		if done, err := log.CloseSystemExit(row, exit, nil); err != nil || done != (i == 0) || log.ring[0].Status != RunFailed {
			t.Fatal("closure", done, err)
		}
	}
}
