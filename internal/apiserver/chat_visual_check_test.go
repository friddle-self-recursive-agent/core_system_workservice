package apiserver

import (
	"os"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestChatVisualCheckPackage(t *testing.T) {
	raw, err := os.ReadFile("../setup/default_scheme.yaml")
	if err != nil {
		t.Fatal(err)
	}
	sch, err := scheme.Load(raw)
	if err != nil {
		t.Fatal(err)
	}
	kind, err := sch.Lookup("Workflow")
	if err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile("../../docs/chat-modes/self-check/workflow.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := scheme.ValidateDoc(kind, raw); err != nil {
		t.Fatal(err)
	}
	if err := workflow.ValidateDecl(raw, sch); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	runs := workflow.NewRunLog(&workflow.RunOptions{
		Specs:             workflow.DocsSpecs{Lookup: func(string) ([]byte, bool) { return raw, true }},
		NodeExecuteRunner: chatVisualRunner{},
	})
	outcome := runs.StartRunOutcome(workflow.TriggerRecord{
		Type: "ManualRun", Source: "manual", Route: "workflows/" + chatVisualCheckWorkflow, ReceivedAt: now, At: now,
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: chatVisualCheckWorkflow})
	rows := runs.State().Runs
	if !outcome.Accepted || len(rows) != 1 || rows[0].Phase != "Analyzing" ||
		rows[0].SuspendWhy != workflow.SuspendNodeExecute {
		t.Fatalf("manually triggered audit did not dispatch the first node: %+v", rows)
	}
	if !chatVisualCheckAnchor(chatVisualCheckWorkflow, "Session/cored/real-session") ||
		chatVisualCheckAnchor("other-workflow", "Session/cored/real-session") ||
		chatVisualCheckAnchor(chatVisualCheckWorkflow, "Session/cored/two/levels") {
		t.Fatal("chat audit anchors were not scoped to the audit workflow")
	}
}

type chatVisualRunner struct{}

func (chatVisualRunner) RunNode(workflow.RunRecord, workflow.NodeView) {}
