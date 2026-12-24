package workflow

import "testing"

func TestRemoteReceiptBoundToAttempt(t *testing.T) {
	orig := RunRecord{Run: 1, Phase: "Executing", Status: RunSuspended, SuspendWhy: SuspendAgentCLI, Involved: "ChangePlan/test/build", History: []HistoryRow{{To: "Executing", On: EdgeAgentCLISpawn, At: "first"}}}
	r := &RunLog{ring: []RunRecord{orig}}
	if !r.AttachAttemptSession(orig, "abc") || !r.AttachAttemptSession(orig, "abc") || r.AttachAttemptSession(orig, "other") {
		t.Fatal("session must be pinned")
	}
	r.ring[0].History = append(r.ring[0].History, HistoryRow{To: "Executing", On: EdgeAgentCLIRetry, At: "next"})
	if r.AttachAttemptSession(orig, "abc") || r.RecordArtifact(1, NodeArtifact{Kind: "AgentReport", Name: "old", Phase: "Executing", Attempt: "first"}) || r.RecordRawSession(1, RawSessionRef{DocName: "old", Phase: "Executing", Attempt: "first"}) {
		t.Fatal("stale attempt recorded")
	}
	if !r.AttachAttemptSession(r.ring[0], "next") || !r.RecordArtifact(1, NodeArtifact{Kind: "AgentReport", Name: "new", Phase: "Executing", Attempt: "next"}) || r.ring[0].SessionID != "next" {
		t.Fatal("retry not accepted")
	}
}
