package docstatus

import "testing"

func TestPrecedenceAndLegacyReference(t *testing.T) {
	if got := Effective("ReferenceDoc", ""); got != Reference {
		t.Fatalf("legacy ReferenceDoc effective=%s", got)
	}
	if got := Effective("ReferenceDoc", "status: active\n"); got != Active {
		t.Fatalf("explicit active override=%s", got)
	}
	if got := Effective("Desc", "status: reference\n"); got != Reference {
		t.Fatalf("explicit reference=%s", got)
	}
	if got := Effective("ReferenceDoc", "disabled: true\nstatus: reference\n"); got != Disabled {
		t.Fatalf("disabled precedence=%s", got)
	}
	snap := SnapshotOf("Desc", "status: reference\ndocScope: devops\nenvironments:\n  - test\n", "sha1", true, "t1", "base1", "test")
	if snap.Status != Draft || snap.EffectiveStatus != Reference || !snap.Draft || !snap.ReferenceOnly || snap.DocScope != "devops" {
		t.Fatalf("snapshot=%+v", snap)
	}
	if len(snap.Environments) != 1 || snap.Environments[0] != "test" {
		t.Fatalf("envs=%v", snap.Environments)
	}
	dis := SnapshotOf("Desc", "disabled: true\nstatus: reference\n", "sha1", true, "t1", "")
	if dis.Status != Disabled || dis.EffectiveStatus != Disabled || !dis.Draft || !dis.Disabled || dis.ReferenceOnly {
		t.Fatalf("disabled snapshot=%+v", dis)
	}
	if doc := (Snapshot{Status: Draft, EffectiveStatus: Reference, Version: "v", Draft: true, DraftUpdatedAt: "t", ReferenceOnly: true, DocScope: "devops", Environments: []string{"test"}}); doc.Status != Draft {
		t.Fatal(doc)
	}
}
