package workflow

import (
	"encoding/json"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
)

func TestGeneratedRunRecordCompatibility(t *testing.T) {
	old := runtimestore.RunRow{SpecJSON: "{\"workflowScope\":\"legacy\",\"parentRun\":\"3\",\"suspendWhy\":\"service\",\"unknown\":\"future\"}"}
	run := runFromRow(old)
	if run.WorkflowScope != "legacy" || run.ParentRun != 3 || run.SuspendWhy != "service" {
		t.Fatalf("legacy row was lost")
	}
	var row map[string]string
	if err := json.Unmarshal([]byte(runToRow(run).SpecJSON), &row); err != nil {
		t.Fatal(err)
	}
	if row["parentRun"] != "3" || row["suspendWhy"] != "service" || row["workflowScope"] != "legacy" {
		t.Fatalf("wire format changed")
	}
	patch := specFromJSON(old.SpecJSON)
	patch["suspendWhy"] = ""
	if specFromJSON(mustJSON(patch))["unknown"] != "future" {
		t.Fatal("partial update discarded unknown key")
	}
	if specFromJSON("null") == nil {
		t.Fatal("null must return a writable map")
	}
}
