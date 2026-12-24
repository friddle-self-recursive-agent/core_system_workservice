package workflow

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
	"testing"
)

func TestSharedStageAdmissionAndRestore(t *testing.T) {
	docs := DocsSpecs{Lookup: func(string) ([]byte, bool) {
		return []byte("metadata: {scope: team}\nspec:\n  enabled: true\n  planStages: {build: {stage: build}}\n"), true
	}}
	run := &RunLog{opts: RunOptions{Specs: docs}}
	if reason := run.applyStartSpec(&startPlan{wf: "ship"}, TriggerRecord{}); reason == "" {
		t.Fatal("manual start accepted without plan")
	}
	stageView := func(scope, name, system, stage string, _ *delivery.Bindings) SpecView {
		return SpecView{Scope: scope, Nodes: []NodeView{{Name: stage, AgentWorkRef: "WorkScheme/" + system + "/" + stage}}}
	}
	run.opts.ReviewedStageSpec = stageView
	b := &delivery.Bindings{StageScheme: "SystemScheme/app/default", WorkflowDigest: ExecutionSpecDigest(stageView("team", "ship", "app", "build", nil))}
	trigger := TriggerRecord{PlanInputs: b, ChangeSystem: "app", ChangeStage: "build", ReplayWorkflowScope: "team"}
	if why := run.applyStartSpec(&startPlan{wf: "ship"}, trigger); why != "" {
		t.Fatal(why)
	}
	trigger.ChangeStage = "release"
	if why := run.applyStartSpec(&startPlan{wf: "ship"}, trigger); why == "" {
		t.Fatal("wrong stage accepted")
	}
	rec := RunRecord{Workflow: "ship", WorkflowScope: "team", RunRequest: &RunRequest{System: "app", Stage: "build"}, PlanInputs: b}
	run.restoreRunNodes(&rec)
	if len(rec.Nodes) != 1 || rec.Nodes[0].Name != "build" || rec.WorkScope() != "app" || rec.WorkflowScope != "team" {
		t.Fatal("lost binding")
	}
}
