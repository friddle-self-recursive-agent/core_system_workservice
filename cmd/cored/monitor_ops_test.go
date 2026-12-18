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
