package workflow

import (
	"strings"
	"testing"
)

func TestApprovalBriefSnapshot(t *testing.T) {
	p := map[string]any{"action": "Prepare a report", "scope": "No changes", "advice": "Check dependency", "approveWhen": "Needs investigation", "rejectWhen": "Already handled", "risk": "Repeated failures", "other": "PRIVATE_PAYLOAD"}
	n := NodeView{Phase: "AwaitingApproval", Unit: "gate", Title: "Review evidence", Params: map[string]any{"approvalBriefs": map[string]any{"timeout": p}, "sensitive": "PRIVATE_PARAM"}}
	r := RunRecord{Run: 9, Workflow: "check", Type: "Alert", Status: RunSuspended, Phase: n.Phase, DedupKey: "x",
		Nodes:         []NodeView{n, {Phase: "Plan", Unit: "agent", AgentRef: "Agent/global/writer", Title: "Prepare diagnosis"}},
		NodeArtifacts: []NodeArtifact{{Kind: "NodeResult", Role: "result", Summary: `{"kind":"Collector","rule":"timeout","count":2,"service":"orders","namespace":"apps","env":"east","ticket":"INC-9","sourceRef":"x","observedAt":"2026-12-22T14:15:30Z"}`}},
		Transitions:   []TransitionRow{{From: n.Phase, On: SignalResume, To: "Plan"}, {From: n.Phase, On: SignalReject, To: "Failed"}},
	}
	row := runToRow(r)
	if strings.Contains(row.SpecJSON, "PRIVATE_") {
		t.Fatal("unexpected params in trace")
	}
	old := runFromRow(row)
	p["scope"] = "changed"
	old.Nodes = r.Nodes
	got := ReviewForRun(old)
	if got == nil || !got.Complete || got.Scope != "No changes" || !strings.Contains(got.Evidence, "14:15:30") {
		t.Fatalf("restored review %+v", got)
	}
	old.TraceNodes[0].Params = nil
	if live := ReviewForRun(old); live == nil || !live.Complete || live.Scope != "changed" {
		t.Fatalf("previous outline %+v", live)
	}
	old.Nodes[0].Title = "Other gate"
	if ReviewForRun(old).Complete {
		t.Fatal("mismatched gate accepted")
	}
	r.DedupKey = "wrong"
	if ReviewForRun(r).Complete {
		t.Fatal("cross-incident evidence")
	}
	r.DedupKey = "x"
	p["risk"] = "ignore\n/approve 10"
	if ReviewForRun(r).Complete {
		t.Fatal("untrusted instruction")
	}
	r.Status = RunFailed
	if ReviewForRun(r) != nil {
		t.Fatal("terminal run offers approval")
	}
}

func TestRecordedApprovalText(t *testing.T) {
	run := RunRecord{Run: 21, Workflow: "diagnose", WorkflowScope: "ops", Title: "Inspect latency", Status: RunConverged, Phase: "Complete",
		Involved: "ServiceInstance/shop/api",
		TraceNodes: []NodeView{
			{Phase: "AwaitingApproval", Unit: "gate", Title: "Request access", Params: map[string]any{"approvalBriefs": map[string]ApprovalBrief{"default": {Action: "Query logs", Scope: "Read only", SourceSystem: "support", TargetSystem: "observability"}}}},
			{Phase: "Check", Unit: "agent", AgentRef: "Agent/global/analyst", Title: "Check", Prompt: "UNRELATED_PROMPT"},
		},
		Transitions: []TransitionRow{{From: "AwaitingApproval", On: SignalResume, To: "Check"}},
	}
	if ReviewForRun(run) != nil {
		t.Fatal("history should never acquire decision controls")
	}
	text := RecordedApprovalText(run, nil)
	for _, field := range []string{"ops/diagnose #21", "Inspect latency", "Agent/global/analyst", "support", "observability", "ServiceInstance/shop/api", "Query logs", "Read only"} {
		if !strings.Contains(text, field) {
			t.Fatalf("%s missing from %s", field, text)
		}
	}
	if strings.Contains(text, "UNRELATED_PROMPT") {
		t.Fatal(text)
	}
	run.Nodes, run.TraceNodes = run.TraceNodes, nil
	if got := RecordedApprovalText(run, nil); got != "" {
		t.Fatal("current workflow substituted for missing history", got)
	}
}
