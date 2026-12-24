package main

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestWorkflowAgentInputsRunRequest(t *testing.T) {
	run := workflow.RunRecord{Run: 10, ReplayOf: 8, Workflow: "shared", RunRequest: &workflow.RunRequest{
		Intent: "核对报告", Context: "只读取指定版本", System: "shop", SourceWorkflow: "Workflow/shop/source",
	}}
	node := workflow.NodeView{Name: "check", Unit: "agent"}
	if _, ok := workflowAgentInputs(run, node, nil)["trigger"]; ok {
		t.Fatal("undeclared trigger leaked into node")
	}
	node.ContextFields = []string{"trigger"}
	in := workflowAgentInputs(run, node, nil)["trigger"].(map[string]string)
	if in["request"] != "核对报告" || in["context"] != "只读取指定版本" || in["system"] != "shop" || in["sourceRun"] != "8" || in["sourceWorkflow"] != "Workflow/shop/source" {
		t.Fatal(in)
	}
}
