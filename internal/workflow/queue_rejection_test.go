package workflow

import (
	"encoding/json"
	"testing"
	"time"
)

func TestRefusedAdmission(t *testing.T) {
	for _, tc := range []string{"explicit", "legacy", "timeout", "stale", "other-session", "unbound", "busy", "different-node", "contradiction"} {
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
			// A historical receipt must be attributed the same way after a restart.
			r.Status = RunFailed
			r.History = append(r.History, HistoryRow{To: r.Phase, On: EdgeAgentCLIError, SessionID: session}, HistoryRow{To: r.Phase, On: EdgeAgentCLITimeout})
			saved := RunRecordFromRow(runToRow(r))
			if QueueRejection(saved) != want || saved.History[2].On != EdgeAgentCLITimeout {
				t.Fatal(saved.History)
			}
		})
	}
}
