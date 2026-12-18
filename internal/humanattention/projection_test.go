package humanattention

import (
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestProjectionDecisionAndReopen(t *testing.T) {
	now := time.Now().UTC()
	gate := flowbind.InboxRow{Class: flowbind.InboxClassApprovalNeeded, Kind: "workflow", Name: "release", Run: 42, At: now.Format(time.RFC3339Nano)}
	ev := flowbind.InboxRow{Class: flowbind.InboxClassApprovalNeeded, EventID: "request", At: gate.At}
	record := workflow.DeliveryRecord{Type: "ApprovalNeeded", DedupKey: workflow.ApprovalNeededDedupKey(42)}
	req := opslog.EventLog{EventID: ev.EventID, DedupKey: record.DedupKey, Type: record.Type, Ts: now}
	events := []opslog.EventLog{req}
	check := func(want int) {
		t.Helper()
		p := Project([]flowbind.InboxRow{ev, gate, gate}, events)
		if len(p.Items) != want || len(p.Rows) != want || p.Classes[gate.Class] != want || PendingNotification(p.Items, record, "") != (want == 1) {
			t.Fatalf("pending=%d expected, got %+v", want, p)
		}
		if want == 1 && p.Items[0].Key != "run|release#42" {
			t.Fatal(p.Items)
		}
	}
	check(1)
	for _, typ := range []string{"ApprovalGranted", "ApprovalRejected"} {
		events = []opslog.EventLog{req, {Type: typ, Run: 42, Ts: now.Add(time.Second)}}
		check(0)
		later := req
		later.Ts = now.Add(2 * time.Second)
		events = append(events, later)
		check(1)
	}
}

func TestProjectionScopeAndDeadEvent(t *testing.T) {
	now := time.Now().UTC()
	a := flowbind.InboxRow{Class: flowbind.InboxClassDocReview, Kind: "Plan", Name: "doc", Scope: "a"}
	b := a
	b.Scope = "b"
	ev := flowbind.InboxRow{Class: flowbind.InboxClassApprovalNeeded, EventID: "old", At: now.Format(time.RFC3339Nano)}
	p := Project([]flowbind.InboxRow{a, b, a, ev}, []opslog.EventLog{
		{EventID: "old", Type: "ApprovalNeeded", Run: 9, Ts: now},
		{Type: "ApprovalGranted", Run: 9, Ts: now.Add(time.Minute)},
	})
	if len(p.Items) != 2 || p.Items[0].Key != "draft|Plan|a|doc" || p.Items[1].Key != "draft|Plan|b|doc" {
		t.Fatal(p)
	}
}
