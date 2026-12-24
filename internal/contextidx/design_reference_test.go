package contextidx

import (
	"slices"
	"testing"
)

func TestReferenceContextSearch(t *testing.T) {
	ix := New(nil, nil)
	for _, sample := range []struct{ path, meta, tag, word string }{
		{"system_groups/retail/docs/how.md", "docType: ReferenceDoc", "system_group:retail", "salvageorder"},
		{"systems/shop/docs/tips.md", "metadata: {docType: ReferenceDoc}", "system:shop", "couponfallback"},
		{"skills/note.md", "docType: ReferenceDoc\nsystem_group: ops", "system_group:ops", "retrywindow"},
	} {
		body := []byte("---\n" + sample.meta + "\n---\n# How to\n\nDetails\n\nSteps\n\n" + sample.word)
		if !ix.UpsertDesignDoc("design", sample.path, body) {
			t.Fatal(sample.path)
		}
		hits := ix.Find(FindQuery{Q: sample.word, RequireContentMatch: true, K: 4})
		if len(hits) != 1 || hits[0].Doc.Name != sample.path {
			t.Fatalf("term %s: %+v", sample.word, hits)
		}
		keys := tagKeys(hits[0].Doc.Tags)
		if !slices.Contains(keys, sample.tag) || !slices.Contains(keys, "doc:referencedoc") {
			t.Fatalf("tags %v", keys)
		}
	}
}
