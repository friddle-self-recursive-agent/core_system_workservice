package docrepo

import (
	"errors"
	"strings"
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

func TestDocumentHierarchyDepthLimitAndConfiguration(t *testing.T) {
	files := map[string]string{"systems/shop/docs/p1.md": "---\ntitle: p1\n---\n# P1\n"}
	for i := 2; i <= 5; i++ {
		prev := "systems/shop/docs/p" + string(rune('0'+i-1)) + ".md"
		files["systems/shop/docs/p"+string(rune('0'+i))+".md"] = "---\nparentRef: " + prev + "\n---\n# P" + string(rune('0'+i)) + "\n"
	}
	s, err := NewSet("design=" + fixture(t, files))
	if err != nil {
		t.Fatal(err)
	}
	s.BindEngine(engine(true, &fakeBus{}, &fakeOps{}))
	apply := func(name, parent string) error {
		content := "---\nparentRef: " + parent + "\n---\n# " + name + "\n"
		_, err := s.Apply(t.Context(), ApplyRequest{Repo: "design", Path: "systems/shop/docs/" + name + ".md", FieldManager: "editor", Content: []byte(content)})
		return err
	}
	if err := apply("p6", "systems/shop/docs/p5.md"); err != nil {
		t.Fatalf("level 6 rejected: %v", err)
	}
	if err := apply("p7", "systems/shop/docs/p6.md"); !errors.Is(err, ErrInvalid) || err == nil || !strings.Contains(err.Error(), "超过上限 6") {
		t.Fatalf("level 7 not rejected: %v", err)
	}
	s.SetHierarchyDepth(func() int { return 7 })
	if err := apply("p7", "systems/shop/docs/p6.md"); err != nil {
		t.Fatalf("configured depth 7 rejected: %v", err)
	}
}
