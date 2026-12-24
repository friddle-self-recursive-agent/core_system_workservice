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

func TestDesignGroupMountKeepsStableRef(t *testing.T) {
	t.Setenv(DesignGroupMountsEnv, "design/systems/old/docs/shared=retail\ndesign/systems/old/docs/shared/import=warehouse")
	if err := ValidateDesignGroupMounts(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ repo, path, system, want string }{
		{"design", "shared/how.md", "old", "retail"},
		{"design", "shared/import/how.md", "old", "warehouse"},
		{"design", "shared-other/how.md", "old", ""},
		{"another", "shared/how.md", "old", ""},
		{"design", "shared/how.md", "shop", ""},
	} {
		path := "systems/old/docs/" + tc.path
		body := []byte("---\nsystem: " + tc.system + "\ndocType: ReferenceDoc\n---\n# Guide")
		doc := ParseDesignDoc(tc.repo, path, body)
		if doc.Name != path || doc.SystemGroup != tc.want || tc.want != "" && (doc.System != "" || doc.StorageSystem != "old" || !slices.Contains(tagKeys(doc.Tags), "system_group:"+tc.want)) || tc.want == "" && doc.System != tc.system {
			t.Fatal(tc, doc)
		}
	}
	for _, bad := range []string{"team/systems/a/docs/../x=group", "team/systems/a/docs=g", "team/systems/a/docs/sub=x team/systems/a/docs/sub=y", "team/systems/a/docs/sub=bad/name"} {
		t.Setenv(DesignGroupMountsEnv, bad)
		if ValidateDesignGroupMounts() == nil {
			t.Fatal(bad)
		}
	}
}
