package docrepo

import (
	"testing"
)

func TestReferencesFindAddressesAndLinks(t *testing.T) {
	root := fixture(t, map[string]string{
		"concepts/a.md":       "# a\n",
		"concepts/link.md":    "# link\n\n见 [a](a.md)。\n",
		"concepts/parent.md":  "---\ntitle: child\nparentRef: DesignDoc/core/concepts/a.md\n---\n# child\n",
		"concepts/console.md": "# console\n\n[打开](https://cored.example/#/designdoc/core/concepts%2Fa.md)\n",
		"concepts/prose.md":   "# prose\n\n这篇提到 concepts/a.md 但没有地址。\n",
	})
	s, err := NewSet("core=" + root)
	if err != nil {
		t.Fatal(err)
	}
	refs, err := s.References("core", "concepts/a.md")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Reference{}
	for _, r := range refs {
		got[r.Path] = r
	}
	if len(got) != 3 {
		t.Fatalf("want 3 referrers, got %+v", refs)
	}
	if r, ok := got["concepts/link.md"]; !ok || r.Kind != "link" {
		t.Fatalf("relative link missed: %+v", refs)
	}
	if r, ok := got["concepts/parent.md"]; !ok || r.Kind != "ref" || r.Field != "parentRef" {
		t.Fatalf("frontmatter ref missed: %+v", refs)
	}
	if r, ok := got["concepts/console.md"]; !ok || r.Kind != "ref" {
		t.Fatalf("console link missed: %+v", refs)
	}
	if _, ok := got["concepts/prose.md"]; ok {
		t.Fatal("prose mention counted as a reference")
	}
	if refs, err := s.References("core", "concepts/absent.md"); err != nil || len(refs) != 0 {
		t.Fatalf("absent target: %+v %v", refs, err)
	}
}
