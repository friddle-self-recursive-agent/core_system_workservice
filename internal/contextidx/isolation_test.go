package contextidx

import (
	"strings"
	"testing"
)

func TestCandidateCacheIsolation(t *testing.T) {
	clearPackCache291(t)
	old := CacheThreshold()
	SetCacheThreshold(60)
	defer SetCacheThreshold(old)
	ix := New(nil, nil)
	ix.UpsertDesignDoc("r", "systems/a/docs/a.md", []byte("# console\nconsole"))
	first := Assemble(ix, []string{"console"}, nil, []MemoryItem{{Note: "privateA"}}, 8)
	first.Tags[0] = "poison"
	if len(first.Chunks) > 0 {
		first.Chunks[0].Name = "poison"
	}
	for _, tag := range []string{"console", "console-ui"} {
		next := Assemble(ix, []string{tag}, nil, []MemoryItem{{Note: "privateB"}}, 8)
		if !strings.HasPrefix(next.CacheWhy, "hit:") || !strings.Contains(next.Prompt, "privateB") || strings.Contains(next.Prompt, "privateA") || strings.Contains(next.Prompt, "poison") || next.Tags[0] != tag {
			t.Fatal(next)
		}
	}
	if next := Assemble(ix, []string{"console"}, nil, nil, 1); next.CacheKey == first.CacheKey || len(next.Memories) > 0 {
		t.Fatal("k or memory crossed")
	}
	other := New(nil, nil)
	other.UpsertDesignDoc("r", "systems/b/docs/b.md", []byte("# console\nconsole"))
	if next := Assemble(other, []string{"console"}, nil, nil, 8); next.CacheKey == first.CacheKey {
		t.Fatal("index identity crossed")
	}
	packCache.Range(func(_, v any) bool {
		if e := v.(*cacheEntry); e.k == 0 {
			t.Fatal("missing budget")
		}
		return true
	})
}
func TestAllowedBeforeRanking(t *testing.T) {
	ix := New(nil, nil)
	for _, name := range []string{"a", "b", "z"} {
		ix.UpsertDesignDoc("r", "systems/"+name+"/docs/ui.md", []byte("---\ntitle: ui\ntags:\n  - {tag: ui, tag_type: surface}\n---\n# ui\n"))
	}
	for _, ref := range []string{"DesignDoc/r/systems/z/docs/ui.md", "Doc/design/r/systems/z/docs/ui.md"} {
		p := AssembleAllowed(ix, []string{"ui"}, []string{ref}, 1)
		if len(p.Chunks) != 1 || !strings.Contains(p.Chunks[0].Name, "/z/") {
			t.Fatal(p)
		}
	}
	all := []string{"DesignDoc/r/systems/a/docs/ui.md", "DesignDoc/r/systems/b/docs/ui.md", "DesignDoc/r/systems/z/docs/ui.md"}
	ranked := AssembleRanked(ix, []string{"ui"}, all, 1, all[2:])
	if len(ranked.Chunks) != 1 || !strings.Contains(ranked.Chunks[0].Name, "/z/") {
		t.Fatal("verified ref did not rank first", ranked)
	}
	plain := AssembleAllowed(ix, []string{"ui"}, all, 1)
	if len(plain.Chunks) != 1 || !strings.Contains(plain.Chunks[0].Name, "/a/") {
		t.Fatal("ranking hint leaked into ordinary query", plain)
	}
	p := AssembleAllowed(ix, []string{"ui"}, nil, 1)
	if len(p.Chunks)+len(p.Rules)+len(p.Concepts) != 0 {
		t.Fatal("revoked grant reused")
	}
}
