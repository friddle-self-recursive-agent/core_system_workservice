package main

import (
	"bytes"
	"encoding/json"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"path/filepath"
	"testing"
)

func TestRemoteReportArchive(t *testing.T) {
	db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), loadDefaultSchemeForTest(t), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	log := workflow.NewRunLog(nil)
	log.StartRunOutcome(workflow.TriggerRecord{Seq: 1, Type: "GhIssueEvent", Route: "workflows/builtin-devops-core"}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/builtin-devops-core"})
	run := log.State().Runs[0]
	runtime := connectorAgentRuntime{repo: db, ops: &opsRunBridge{runs: log}}
	node := workflow.NodeView{Name: "worker", Phase: run.Phase}
	for _, result := range []connectorAgentReceipt{
		{SessionID: "summary-only", Status: "completed", Summary: "unit-passed"},
		{SessionID: "report-only", Status: "failed", Report: json.RawMessage(`{"evidence":["unit-failed",{"apiKey":"must-hide"}]}`)},
	} {
		ref, err := runtime.archiveConnectorConversation(t.Context(), run, node, "task", result, nil)
		if err != nil {
			t.Fatal(err)
		}
		obj, err := db.Get(t.Context(), ref.DocKind, ref.DocScope, ref.DocName)
		arts := agentReportArtifacts(run, node, result, []byte("{}"))
		if err != nil || !bytes.Contains(obj.Content, []byte("unit-")) || bytes.Contains(obj.Content, []byte("must-hide")) || len(arts) != 2 || arts[1].Kind != "AgentReport" || bytes.Contains([]byte(arts[1].Summary), []byte("must-hide")) {
			t.Fatal("missing or unsafe session log and report", err)
		}
	}
	if len(log.State().Runs[0].RawSessions) != 2 {
		t.Fatal("missing linked sessions")
	}
}
