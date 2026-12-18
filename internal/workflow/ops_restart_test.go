package workflow

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"testing"
)

func TestOpsRestartUsesOneRetryOnlyForPersistedInspect(t *testing.T) {
	store, err := runtimestore.Open("sqlite", "")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	n := NodeView{Name: "kubernetes", Unit: "connectops", Op: "inspect", Connector: "connectops-kubernetes", Phase: "Deploying"}
	spec := opsSpec
	spec.Nodes = []NodeView{n}
	opts := &RunOptions{Store: store, Specs: SpecFunc(func(string) SpecView { return spec }), ConnectOpsRunner: &countedOpsRunner{},
		ResumeInterruptedInspect: func(run RunRecord, node NodeView) bool { return node.Name == n.Name }}
	live := NewRunLog(opts)
	live.StartRun(opsRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"})
	live.Advance()
	live.Advance()
	if opsRetryCount(live.State().Runs[0].History) != 0 {
		t.Fatal("live execution was duplicated")
	}
	restored := NewRunLog(opts)
	original := restored.ring[0]
	if !restored.canResumeInspect(&original) {
		t.Fatalf("restored inspector did not match: status=%s anchor=%s history=%v nodes=%v", original.Status, original.restoredInspectAt, original.History, original.Nodes)
	}
	for _, kind := range []string{"changed", "completed", "error", "override", "write"} {
		run := original
		run.Nodes = []NodeView{n}
		run.History = append([]HistoryRow(nil), original.History...)
		switch kind {
		case "changed":
			run.Nodes[0].Connector = "connectops-elk"
		case "completed":
			run.NodeArtifacts = []NodeArtifact{{Node: n.Name, Role: "result", Kind: "NodeResult"}}
		case "error":
			run.History = append(run.History, HistoryRow{On: EdgeOpsError})
		case "override":
			run.NodeParams = map[string]string{"custom": "x"}
		case "write":
			run.Nodes[0].Op = "release-publish"
			run.History[len(run.History)-1].Evidence = opsAnchorEvidence(run.Nodes[0])
		}
		if restored.canResumeInspect(&run) {
			t.Fatal(kind)
		}
	}
	restored.Advance()
	restored.Advance()
	h := restored.State().Runs[0].History
	if opsRetryCount(h) != 1 || h[len(h)-1].Actor != "system:restart" {
		t.Fatalf("missing recovery marker: %v", h)
	}
	again := NewRunLog(opts)
	again.Advance()
	if opsRetryCount(again.State().Runs[0].History) != 1 {
		t.Fatal("second restart must not add another retry")
	}
}
