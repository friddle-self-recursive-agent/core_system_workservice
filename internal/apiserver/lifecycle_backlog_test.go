package apiserver

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/report"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"testing"
)

func TestCollectorHoldRequiresOriginalDisposition(t *testing.T) {
	s := report.Spec{Run: 2, System: "sample", Source: "ServiceInstance/sample/edge", Revision: "ticket", Evidence: []string{"event/e"}, Verdict: "code"}
	row := workflow.RunRecord{Run: s.Run, Status: workflow.RunConverged, EventID: "e", DedupKey: "k", History: []workflow.HistoryRow{{From: "review", On: "held", To: "stop"}}, NodeArtifacts: []workflow.NodeArtifact{{Node: "gate", Kind: "NodeResult", Phase: "review", Summary: `{"kind":"Collector","system":"sample","route":"code","report":"r","sourceRef":"k","ticket":"ticket","instance":"ServiceInstance/sample/edge"}`}}}
	if !wasHeld(row, s, "r") {
		t.Fatal("lost valid hold")
	}
	for name, f := range map[string]func(*workflow.RunRecord){
		"unsupported": func(r *workflow.RunRecord) {
			r.History = []workflow.HistoryRow{{From: "review", On: "unsupported", To: "stop"}}
		},
		"wrong event":      func(r *workflow.RunRecord) { r.EventID = "other" },
		"different source": func(r *workflow.RunRecord) { r.DedupKey = "other" },
		"child":            func(r *workflow.RunRecord) { r.ParentRun = 1 },
		"failed":           func(r *workflow.RunRecord) { r.Status = workflow.RunFailed },
		"replay":           func(r *workflow.RunRecord) { r.ReplayOf = 1 },
		"missing receipt":  func(r *workflow.RunRecord) { r.NodeArtifacts = nil },
	} {
		r := row
		f(&r)
		if wasHeld(r, s, "r") {
			t.Error(name)
		}
	}
	if wasHeld(row, s, "other") {
		t.Error("unrelated report")
	}
}
