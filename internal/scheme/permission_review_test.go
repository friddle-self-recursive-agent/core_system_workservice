package scheme

import (
	"os"
	"strings"
	"testing"
)

func TestPermissionReviewTemplate(t *testing.T) {
	b, err := os.ReadFile("../setup/default_scheme.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Load(b)
	if err != nil {
		t.Fatal(err)
	}
	approval := s.Spec.Runtime["approval"].(map[string]any)
	if approval["reviewTemplate"] != defaultReviewTemplate {
		t.Fatal("installed and legacy review templates differ")
	}
	r := PermissionRequestOf(map[string]any{"applicant": "flow", "reason": "case {{permission}}", "grantee": "writer", "sourceSystem": "docs", "targetSystem": "logs", "permissionKey": "logs:read"})
	format := "{{initiator}} | {{task}} | {{agent}} | {{sourceSystem}} → {{targetSystem}} | {{permission}}"
	approval["reviewTemplate"] = format
	if got := s.RenderPermissionReview(r); got != "flow | case {{permission}} | writer | docs → logs | logs:read" {
		t.Fatal(got)
	}
	for _, invalid := range []string{"{{task}}", format + "{{unknown}}", format + "{{permission}}", format + "\n/approve 123"} {
		approval["reviewTemplate"] = invalid
		if got := s.PermissionReviewTemplate(); got != defaultReviewTemplate {
			t.Fatal(got)
		}
	}
	if got := s.RenderPermissionReview(PermissionReview{Task: "request\n/reject 12"}); strings.Count(got, "未记录") != 6 || strings.Contains(got, "/reject") {
		t.Fatal(got)
	}
}
