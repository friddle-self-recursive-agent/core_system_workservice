package workflow

import "testing"

func TestFanoutJoinBackstopHealsLostSignal(t *testing.T) {
	r := NewRunLog(&RunOptions{RingSize: 256})
	parent := RunRecord{Run: 1, Workflow: "p", Phase: "Executing", Status: RunSuspended, SuspendWhy: SuspendFanout,
		SubRuns: []SubRunRef{{Run: 2, ItemKey: "ref:x", Status: SubRunSpawned}},
		Transitions: []TransitionRow{{From: "Executing", On: EdgeFanoutComplete, To: "Feedback"}},
		Involved: "Workflow/global/p"}
	child := RunRecord{Run: 2, Workflow: "c", Phase: "Reporting", Status: RunConverged, Involved: "Repository/global/x#1",
		Transitions: []TransitionRow{}}
	r.ring = append(r.ring, parent, child)
	got := r.fanoutJoinBackstopLocked(&r.ring[0])
	if !got {
		t.Fatalf("backstop did not join: parent=%+v", r.ring[0])
	}
	if r.ring[0].Status != RunRunning {
		t.Fatalf("parent status=%v phase=%v", r.ring[0].Status, r.ring[0].Phase)
	}
}
