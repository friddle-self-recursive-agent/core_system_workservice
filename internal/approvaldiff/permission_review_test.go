package approvaldiff

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestGeneratedPermissionReviewUsesScheme(t *testing.T) {
	old := schRef
	defer SetScheme(old)
	s := &scheme.Scheme{}
	s.Spec.Runtime = map[string]any{"approval": map[string]any{"reviewTemplate": "{{initiator}} / {{task}} / {{agent}} / {{sourceSystem}} / {{targetSystem}} / {{permission}}"}}
	SetScheme(s)
	doc := buildDoc(workflow.RunRecord{Run: 5}, "AgentAuthReq/demo/read", "review", "analysis", "",
		"spec: {applicant: check, reason: ticket, grantee: reader, sourceSystem: audit, targetSystem: reports, permission: read}")
	if !strings.Contains(doc, "check / ticket / reader / audit / reports / read") || !strings.Contains(doc, "analysis") {
		t.Fatal(doc)
	}
}
