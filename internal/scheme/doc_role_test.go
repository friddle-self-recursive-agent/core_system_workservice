package scheme

import "testing"

func TestDocRoleAndRuntimeReports(t *testing.T) {
	for _, role := range []string{DocRoleRule, DocRoleReference, DocRoleAuxiliary} {
		if !ValidDocRole(role) {
			t.Fatalf("valid role %q rejected", role)
		}
	}
	if ValidDocRole("design") {
		t.Fatal("unknown role accepted")
	}
	rt := DocType{Name: "VerifyReport", Mandatory: "optional"}
	if !rt.IsRuntimeDoc() || rt.EffectiveRole() != DocRoleAuxiliary {
		t.Fatalf("Report docType must be runtime/auxiliary: %+v", rt)
	}
	ref := DocType{Name: "SkillDoc", Category: "design", Role: DocRoleReference}
	if ref.IsRuntimeDoc() || ref.EffectiveRole() != DocRoleReference {
		t.Fatalf("reference docType misclassified: %+v", ref)
	}
	if !IsReferenceDoc("SkillDoc") || !IsReferenceDoc("EnvironmentDoc") || !IsReferenceDoc("NotesDoc") || !IsReferenceDoc("DevDetailsDoc") {
		t.Fatal("new reference doc types missing from lifecycle rules")
	}
}
