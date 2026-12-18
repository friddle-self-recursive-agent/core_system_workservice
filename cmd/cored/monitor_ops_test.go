package main

import (
	"context"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"testing"
)

func TestMonitorScopeAndBinding(t *testing.T) {
	for _, s := range [][2]string{{"bi", "management"}, {"test", "prod"}, {"pressure", "default"}, {"prod", "test"}, {"pressure", "production"}} {
		if monitorNonProduction(s[0], s[1]) {
			t.Errorf("%v must not auto-remediate", s)
		}
	}
	if !monitorNonProduction("pressure", "test-b") || !monitorNonProduction("test", "dev") {
		t.Error("missing allowed namespace")
	}
	cred := `{"url":"https://monitor.invalid","username":"fixture","password":"fixture"}`
	if monitorConfigMatches("elk", cred, map[string]any{"endpoint": "https://other.invalid"}) ||
		!monitorConfigMatches("elk", cred, map[string]any{"endpoint": "https://monitor.invalid"}) {
		t.Fatal("endpoint binding")
	}
	b := &nodeExecuteBridge{}
	for _, r := range []workflow.RunRecord{{}, {Run: 47, Workflow: "unrelated", WorkflowScope: monitorScope}} {
		if _, err := b.inspectMonitor(context.WithValue(context.Background(), monitorRunKey{}, r), nil, "tmux"); err == nil {
			t.Fatal("unrelated workflow can inspect worker")
		}
	}
}
func TestMonitorBlocksBindingOutsideManualWorkflow(t *testing.T) {
	b := &nodeExecuteBridge{}
	for _, r := range []workflow.RunRecord{
		{Workflow: monitorWorkflow, WorkflowScope: monitorScope, Type: "ManualRun", Run: 8},
		{Workflow: "sybran-test-coin-recover", WorkflowScope: monitorScope, Type: "ReconcileTick", Run: 8},
		{Workflow: "sybran-test-coin-recover", WorkflowScope: "global", Type: "ManualRun", Run: 8},
	} {
		if _, err := b.recoverTestBinding(context.WithValue(t.Context(), monitorRunKey{}, r), true); err == nil {
			t.Error("out of scope")
		}
	}
}

func TestMonitorRestartScopedToBoundInspection(t *testing.T) {
	run := workflow.RunRecord{WorkflowScope: monitorScope, Workflow: monitorWorkflow, Type: "TimerTick", Agent: "Agent/global/sybran-monitor-reader"}
	node := workflow.NodeView{Unit: "connectops", Connector: "connectops-kubernetes", Name: "kubernetes", Op: "inspect"}
	if !monitorRestartAllowed(run, node) {
		t.Fatal("missing scheduled inspector")
	}
	for _, field := range []string{"op", "scope", "connector", "type", "params", "identity", "dispatch"} {
		r, n := run, node
		switch field {
		case "op":
			n.Op = "restore-test-binding"
		case "scope":
			r.WorkflowScope = "global"
		case "connector":
			n.Connector = "connectops-gh"
		case "type":
			r.Type = "ManualRun"
		case "params":
			n.Params = map[string]any{"custom": true}
		case "identity":
			r.Agent = "other"
		case "dispatch":
			n.Dispatch = "http"
		}
		if monitorRestartAllowed(r, n) {
			t.Fatal(field)
		}
	}
}
