package workflow

import (
	"encoding/json"
	"testing"
	"time"
)

func TestRefusedAdmission(t *testing.T) {
	for _, tc := range []string{"explicit", "legacy", "timeout", "stale", "other-session", "unbound", "busy", "different-node", "contradiction", "active-worker"} {
		t.Run(tc, func(t *testing.T) {
			attempt := time.Now().UTC().Format(time.RFC3339Nano)
			session := "worker-lock-check-73"
			receipt := map[string]string{"sessionId": session, "attempt": attempt, "status": "failed", "decision": "blocked", "summary": "example system paused"}
			r := RunRecord{Run: 8, Phases: []string{"Preparing"}, Workflow: "pipeline", Involved: "ChangePlan/service/plan", Phase: "Preparing", Status: RunSuspended, SuspendWhy: SuspendAgentCLI,
				TraceNodes: []NodeView{{Name: "prepare", Phase: "Preparing"}}, History: []HistoryRow{{To: "Preparing", On: EdgeAgentCLISpawn, At: attempt}}}
			switch tc {
			case "explicit":
				receipt["summary"] = ""
				receipt["errorCode"] = "queue_rejected"
			case "stale":
				receipt["attempt"] = "stale"
			case "other-session":
				receipt["sessionId"] = "another"
			case "unbound":
				session = "agent"
				receipt["sessionId"] = session
			case "busy":
				receipt["summary"] = "workspace busy with different attempt"
			case "active-worker":
				r.Worker = &WorkerReport{Run: r.Run, Attempt: attempt, Process: "running", WorkspaceLock: "held"}
			}
			raw, _ := json.Marshal(receipt)
			a := NodeArtifact{Kind: "AgentSessionReceipt", Node: "prepare", Role: "session", Name: "prepare:" + session, Phase: r.Phase, Attempt: attempt, Summary: string(raw)}
			if tc == "different-node" {
				a.Node = "other"
				a.Name = "other:" + session
			}
			if tc != "timeout" {
				r.NodeArtifacts = []NodeArtifact{a}
			}
			if tc == "contradiction" {
				r.NodeArtifacts = append(r.NodeArtifacts, NodeArtifact{Kind: "NodeResult", Phase: r.Phase, Attempt: attempt})
			}
			log := &RunLog{ring: []RunRecord{r}}
			log.AgentCLISignal(TriggerRecord{Type: SignalAgentCLIDone, TargetRun: r.Run, Level: "error"}, session)
			got := log.ring[0]
			want := tc == "legacy" || tc == "explicit"
			if (got.Status == RunFailed) != want || QueueRejection(got) != want || RecoveryReady(got) {
				t.Fatal(got.Status, got.History)
			}
			r.History = append(r.History, HistoryRow{To: r.Phase, On: EdgeAgentCLIError, SessionID: session})
			restart := &RunLog{ring: []RunRecord{RunRecordFromRow(runToRow(r))}}
			restart.ring[0].operatorPaused = true
			restart.Advance()
			if restart.ring[0].Status != RunSuspended || len(restart.ring[0].History) != 2 {
				t.Fatal("manual pause must be preserved")
			}
			restart.ring[0].operatorPaused = false
			restart.Advance()
			restart.Advance()
			after := restart.ring[0]
			if (after.Status == RunFailed) != want || after.History[1].On != EdgeAgentCLIError ||
				want && (len(after.History) != 3 || after.History[2].On != EdgeQueueRejected) ||
				!want && len(after.History) != 2 {
				t.Fatal(after.Status, after.History)
			}
			// An already terminal record must retain the original timeout.
			r.Status = RunFailed
			r.History = append(r.History, HistoryRow{To: r.Phase, On: EdgeAgentCLITimeout})
			saved := RunRecordFromRow(runToRow(r))
			if QueueRejection(saved) != want || saved.History[2].On != EdgeAgentCLITimeout {
				t.Fatal(saved.History)
			}
		})
	}
}
