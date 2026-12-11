package apiserver

import (
	"os"
	"testing"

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
	if !chatVisualCheckAnchor(chatVisualCheckWorkflow, "Session/cored/real-session") ||
		chatVisualCheckAnchor("other-workflow", "Session/cored/real-session") ||
		chatVisualCheckAnchor(chatVisualCheckWorkflow, "Session/cored/two/levels") {
		t.Fatal("chat audit anchors were not scoped to the audit workflow")
	}
}
