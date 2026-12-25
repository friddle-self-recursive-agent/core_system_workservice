package contextidx

import "testing"

// disabledDesignFixture 读源叠加停用态口面（docrepo 适配器的测试替身）。
type disabledDesignFixture struct {
	*designFakeSource
	disabled map[string]bool
}

func (s *disabledDesignFixture) Disabled(repo, path string) (bool, error) {
	return s.disabled[repo+"\x00"+path], nil
}

// 停用文档不进索引（关键词检索不可见）；恢复后同一事件跟随路重新并入。
func TestDisabledDesignDocsLeaveIndex(t *testing.T) {
	const repo, name = "core_design", "rule/rule_eng.md"
	src := &disabledDesignFixture{designFakeSource: designFixtureSource()}
	ix := New(nil, nil)
	if err := ix.BuildDesignDocs(src); err != nil {
		t.Fatal(err)
	}
	if ix.DesignLen() != 3 {
		t.Fatalf("baseline design docs = %d, want 3", ix.DesignLen())
	}
	version := ix.Version()

	src.disabled = map[string]bool{repo + "\x00" + name: true}
	ix.refreshDesignDoc(src, repo, name)
	if _, found := ix.Get(DesignDocKind, DesignDocScope(repo), DesignDocName(name)); found {
		t.Fatal("disabled design doc stayed in the index")
	}
	if ix.DesignLen() != 2 {
		t.Fatalf("design docs after disable = %d, want 2", ix.DesignLen())
	}
	for _, hit := range ix.Find(FindQuery{Q: "800 行", K: 5}) {
		if hit.Doc.Name == name {
			t.Fatalf("search surfaced a disabled document: %+v", hit.Doc)
		}
	}
	if ix.Version() == version {
		t.Fatal("disable must advance the index version (mention catalogue caches key on it)")
	}

	src.disabled = nil
	ix.refreshDesignDoc(src, repo, name)
	if ix.DesignLen() != 3 {
		t.Fatalf("design docs after enable = %d, want 3", ix.DesignLen())
	}
	plain := ix.Find(FindQuery{Q: "800 行", K: 5})
	if len(plain) == 0 || plain[0].Doc.Name != name {
		t.Fatalf("find(800 行) did not rank the re-enabled rule first: %+v", plain)
	}
}

// 全量构建同样跳过停用文档（重启后索引与读面一致）。
func TestBuildDesignDocsSkipsDisabled(t *testing.T) {
	src := &disabledDesignFixture{designFakeSource: designFixtureSource(),
		disabled: map[string]bool{"core_design\x00concepts/context.md": true}}
	ix := New(nil, nil)
	if err := ix.BuildDesignDocs(src); err != nil {
		t.Fatal(err)
	}
	if ix.DesignLen() != 2 {
		t.Fatalf("design docs = %d, want 2 (disabled concepts/context.md left out)", ix.DesignLen())
	}
	if _, found := ix.Get(DesignDocKind, DesignDocScope("core_design"), DesignDocName("concepts/context.md")); found {
		t.Fatal("disabled design doc was indexed")
	}
}
