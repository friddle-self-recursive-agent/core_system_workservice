package contextidx

import (
	"slices"
	"testing"
)

func TestReferenceContextSearch(t *testing.T) {
	ix := New(nil, nil)
	for _, sample := range []struct{ path, meta, tag, word string }{
		{"systems/shop/docs/tips.md", "metadata: {docType: ReferenceDoc}", "system:shop", "couponfallback"},
		{"systems/orders/docs/how.md", "docType: ReferenceDoc\nsystem: orders", "system:orders", "salvageorder"},
		{"skills/note.md", "docType: ReferenceDoc\nsystem: ops", "system:ops", "retrywindow"},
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

func TestLegacySystemGroupIsNotIndexed(t *testing.T) {
	if designIndexedPath("system_groups/retail/docs/how.md") {
		t.Fatal("legacy group directory was indexed")
	}
	doc := DescribeDesignDoc("system_groups/retail/docs/how.md", []byte("---\ndocType: ReferenceDoc\nsystem_group: retail\n---\n# Guide"))
	if doc.System != "" {
		t.Fatalf("legacy group field set system: %+v", doc)
	}
	doc = DescribeDesignDoc("systems/shop/docs/how.md", []byte("---\ndocType: ReferenceDoc\nsystem: shop\n---\n# Guide"))
	if doc.System != "shop" {
		t.Fatalf("system ownership lost: %+v", doc)
	}
	parsed := ParseDesignDoc("design", "systems/shop/docs/how.md", []byte("---\ndocType: ReferenceDoc\nsystem: shop\n---\n# Guide"))
	if parsed == nil || parsed.System != "shop" || !slices.Contains(tagKeys(parsed.Tags), "system:shop") {
		t.Fatalf("owner/tag missing: %+v", parsed)
	}
}
