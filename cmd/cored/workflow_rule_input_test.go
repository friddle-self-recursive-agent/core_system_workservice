package main

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestMonitorWorkflowRuleInputs(t *testing.T) {
	run := workflow.RunRecord{WorkflowScope: "sybran-resources", Workflow: "sybran-test-operations"}
	s := &scheme.Scheme{}
	docs, refs, err := workflowRuleInputs(s, run)
	if err != nil || len(refs) != 1 || !strings.Contains(docs[refs[0]], "log-level-correction") {
		t.Fatalf("missing policy %v %v", refs, err)
	}
	run.WorkflowScope = "other"
	if docs, _, err := workflowRuleInputs(s, run); err != nil || len(docs) > 0 {
		t.Fatal("scope leak")
	}
	run.WorkflowScope = "sybran-resources"
	rules := map[string]any{}
	s.Spec.Runtime = map[string]any{"workflowRuleBindings": rules}
	if docs, _, err := workflowRuleInputs(s, run); err != nil || len(docs) > 0 {
		t.Fatal("empty override ignored")
	}
	for _, ref := range []string{"DesignDoc/private/rule/read.md", "DesignDoc/cored-builtin/rule/../x.md", "DesignDoc/cored-builtin/rule/absent.md"} {
		rules["Workflow/sybran-resources/sybran-test-operations"] = []any{ref}
		if _, _, err := workflowRuleInputs(s, run); err == nil {
			t.Fatalf("invalid ref allowed: %s", ref)
		}
	}
}
