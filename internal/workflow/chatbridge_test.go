package workflow

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func TestChatBridgeReceiptIsolation(t *testing.T) {
	rec := RunRecord{Run: 42, EventID: "evt", Involved: "origin", Type: schemelib.EventTypeBugReport, Workflow: "bug", DedupKey: "key", Status: "done", NodeArtifacts: []NodeArtifact{{Kind: schemelib.ArtifactKindNodeResult, Role: "result", Summary: `{"issue":42,"reused":true}`}}}
	fake := rec
	fake.ParentRun = 42
	fake.Run = 43
	replay := rec
	replay.ReplayOf = 42
	replay.Run = 44
	log := &RunLog{ring: []RunRecord{rec, fake, replay}}
	get := func(event string, run int64) (BridgeReceipt, bool) {
		return log.BridgeReceipt("origin", rec.Type, "bug", "key", event, run)
	}
	if got, ok := get("", 0); !ok || got.Run != 42 || !strings.Contains(got.Summary, "已有 Issue #42") {
		t.Fatal(got)
	}
	if _, ok := get("other", 42); ok {
		t.Fatal("different event accepted")
	}
	if _, ok := get("evt", 43); ok {
		t.Fatal("child accepted")
	}
	log.ring[0].NodeArtifacts = []NodeArtifact{{Kind: schemelib.ArtifactKindAgentReport, Role: "report", Summary: "result"}}
	if got, ok := get("evt", 42); !ok || got.Summary != "result" {
		t.Fatal(got)
	}
	log.ring[0].Status = "failed"
	if got, ok := get("evt", 42); !ok || got.Summary == "result" {
		t.Fatal("old report survived failure")
	}
}

func TestBridgePublicSummaries(t *testing.T) {
	if blockedReason("```json\n{\"status\":\"blocked\",\"reason\":\"missing source\"}\n```\n[decision:blocked]") != "missing source" || blockedReason("earlier report") != "" {
		t.Fatal("unsafe failure summary")
	}
	raw := `{"kind":"recent-commits","verified":true,"repository":"example/repo","branch":"main","evidence":[{"commit":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","date":"2026-01-01","title":"example change"}]}`
	if got := revisionSummary(raw); !strings.Contains(got, "aaaaaaaa") || !strings.Contains(got, "example change") || revisionSummary(strings.Replace(raw, "true", "false", 1)) != "" {
		t.Fatal(got)
	}
}
