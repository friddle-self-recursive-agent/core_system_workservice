package docrepo

import (
	"errors"
	"testing"
)

func TestReferenceCommitAndParentPreflight(t *testing.T) {
	const path = "systems/shop/docs/tips.md"
	root := fixture(t, map[string]string{"systems/shop/docs/design.md": "# Shop\n"})
	s, err := NewSet("design=" + root)
	if err != nil {
		t.Fatal(err)
	}
	bus, ops := &fakeBus{}, &fakeOps{}
	s.BindEngine(engine(true, bus, ops))
	req := ApplyRequest{Repo: "design", Path: path, FieldManager: "editor", Content: []byte("---\nmetadata: {docType: ReferenceDoc, parentRef: systems/shop/docs/design.md}\n---\n# Tips")}
	res, err := s.Apply(t.Context(), req)
	if err != nil || res.Event.DocType != "ReferenceDoc" || res.Commit == nil || len(ops.rows) != 1 {
		t.Fatalf("commit %v, %v", res, err)
	}
	side := ApplyRequest{Repo: "design", Path: path + ".metadatainfo", FieldManager: "editor", Content: []byte("tags: [skill]\n")}
	meta, err := s.ApplySidecar(t.Context(), side)
	if err != nil || meta.Event.DocType != "ReferenceDoc" {
		t.Fatalf("metadata: %v %v", meta, err)
	}
	top, err := s.Read("design", "systems/shop/docs/design.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{path, "DesignDoc/design/" + path, "systems/shop/docs/design.md", "../other.md", "[first.md, second.md]", "Workflow/global/other"} {
		check := ApplyRequest{Repo: "design", Path: top.Path, BaseSha: top.Sha, FieldManager: "editor", DryRun: true, Content: []byte("---\nparentRef: " + bad + "\n---\n# Shop")}
		if _, err := s.Apply(t.Context(), check); !errors.Is(err, ErrInvalid) {
			t.Errorf("parent %q: %v", bad, err)
		}
	}
	if len(bus.events) != 2 {
		t.Fatal(bus.events)
	}
	req.Content = []byte("---\ndocType: Desc\n---\n# Feature\n\n~~~yaml\ndocType: ReferenceDoc\n~~~\n")
	req.BaseSha = res.Sha
	res, err = s.Apply(t.Context(), req)
	if err != nil || res.Event.DocType != "Desc" {
		t.Fatalf("promotion: %v %v", res, err)
	}
}
