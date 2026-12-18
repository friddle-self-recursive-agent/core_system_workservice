package main

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"testing"
	"time"
)

func TestMonitorRecoveryRequiresOriginalTestEvent(t *testing.T) {
	now := time.Now()
	e := opslog.EventLog{EventID: "evt-test", Ts: now, Source: "connector", Type: "MetricThreshold", Involved: monitorService, DedupKey: "sybran.upstream:faf3037c6af4a3584ee027f9", Note: `{"connector":"connectops-elk","finding":{"environment":"test","namespace":"dev","service":"codie-coin-service","rule":"rabbitmq-password-rejected","count":38},"sampleRun":1057}`}
	sample := workflow.RunRecord{Run: 1057, Type: "TimerTick", WorkflowScope: monitorScope, Workflow: monitorWorkflow}
	parent := workflow.RunRecord{Run: 1058, Type: e.Type, EventID: e.EventID, Involved: e.Involved, DedupKey: e.DedupKey, WorkflowScope: monitorScope, Workflow: "sybran-service-monitor"}
	ops := workflow.RunRecord{Run: 1059, Type: "sub:plan-item", ParentRun: 1058, EventID: e.EventID, Involved: e.Involved, WorkflowScope: monitorScope, Workflow: testOpsWorkflow, NodeArtifacts: []workflow.NodeArtifact{
		{Node: "inspect", Kind: "NodeResult", Role: "result", Summary: `{"route":"test-ops","sourceRef":"sybran.upstream:faf3037c6af4a3584ee027f9","sampleRun":1057,"env":"test","namespace":"dev","service":"codie-coin-service","rule":"rabbitmq-password-rejected","count":38,"frame":""}`},
	}}
	check := func(want bool) {
		t.Helper()
		if got := recoverySource(ops, parent, sample, e, now); got != want {
			t.Fatalf("allowed=%v want=%v", got, want)
		}
	}
	check(true)
	e.Source = "agent"
	check(false)
	e.Source = "connector"
	e.Ts = now.Add(-16 * time.Minute)
	check(false)
	e.Ts = now
	parent.WorkflowScope = "prod"
	check(false)
	parent.WorkflowScope = monitorScope
	sample.Type = "ManualRun"
	check(false)
	sample.Type = "TimerTick"
	ops.NodeArtifacts[0].Node = "triage"
	check(false)
}
