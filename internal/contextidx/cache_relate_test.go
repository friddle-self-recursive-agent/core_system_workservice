package contextidx

import "testing"

// 2026-12-01 用户裁决：tag×tag 整体相关性 ≥ 阈值即复用缓存；docTypes/记忆尾/版本须全等。
// 阈值由定时分析 workflow 热调（SetCacheThreshold / runtime.ctxPackCache）——测试用两档验证门控。
func TestCacheRelativityReuse(t *testing.T) {
	src := designFixtureSource()
	ix := New(nil, nil)
	if err := ix.BuildDesignDocs(src); err != nil {
		t.Fatalf("BuildDesignDocs: %v", err)
	}
	SetCacheThreshold(60)
	defer SetCacheThreshold(80)
	p1 := Assemble(ix, []string{"console"}, []string{}, nil, 8)
	if p1.CacheWhy != "" {
		t.Fatalf("首发包不应带复用词形: %q", p1.CacheWhy)
	}
	// 近邻 tag 集（console-ui 与 console 段亲和 66.7 ≥ 60）→ 相关性复用
	p2 := Assemble(ix, []string{"console-ui"}, []string{}, nil, 8)
	if p2.CacheWhy == "" {
		t.Fatalf("近邻 tag 集未触发相关性复用（rel=%.1f）", tagRelativity([]string{"console-ui"}, []string{"console"}))
	}
	// 动态面全等红线：记忆账尾不同 → 不得复用
	p3 := Assemble(ix, []string{"console"}, []string{}, []MemoryItem{{At: "2026-12-01T00:00:00Z", Note: "x"}}, 8)
	if p3.CacheWhy != "" {
		t.Fatalf("记忆账尾变了不该复用: %q", p3.CacheWhy)
	}
	// 阈值热调抬到 70 → 66.7 不再命中（定时分析 workflow 调阈值的门控语义）
	SetCacheThreshold(70)
	p4 := Assemble(ix, []string{"console-ui"}, []string{}, nil, 8)
	if p4.CacheWhy != "" {
		t.Fatalf("阈值 70 下 66.7 不应复用: %q", p4.CacheWhy)
	}
}
