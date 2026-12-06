package contextidx

import "testing"

// 2026-12-01 用户裁决：tag×tag 整体相关性 ≥ 阈值即复用缓存；docTypes/版本须全等。
// 阈值由定时分析 workflow 热调（SetCacheThreshold / runtime.ctxPackCache）——测试用两档验证门控。
// #291 根因⑤语义升级：cacheKey 去时间化（记忆账尾不进键——~4 分钟翻新曾使代内缓存全失效）；
// 首发包 CacheWhy="miss"（不再为空），精确键命中="hit:精确键复用"。
func clearPackCache291(t *testing.T) {
	t.Helper()
	packCache.Range(func(k, _ any) bool {
		packCache.Delete(k)
		return true
	})
}

func TestCacheRelativityReuse(t *testing.T) {
	src := designFixtureSource()
	ix := New(nil, nil)
	if err := ix.BuildDesignDocs(src); err != nil {
		t.Fatalf("BuildDesignDocs: %v", err)
	}
	SetCacheThreshold(60)
	defer SetCacheThreshold(80)
	clearPackCache291(t)
	p1 := Assemble(ix, []string{"console"}, []string{}, nil, 8)
	if p1.CacheWhy != "miss" {
		t.Fatalf("首发包应带 miss 词形: %q", p1.CacheWhy)
	}
	// 近邻 tag 集（console-ui 与 console 段亲和 66.7 ≥ 60）→ 相关性复用
	p2 := Assemble(ix, []string{"console-ui"}, []string{}, nil, 8)
	if p2.CacheWhy == "" || (p2.CacheWhy != "hit:精确键复用" && !startsWithHitReuse(p2.CacheWhy)) {
		t.Fatalf("近邻 tag 集未触发复用（rel=%.1f why=%q）", tagRelativity([]string{"console-ui"}, []string{"console"}), p2.CacheWhy)
	}
	// #291 根因⑤：记忆账尾变化不再翻键拦命中（去时间化——同键=精确命中，账尾翻新不失效）。
	p3 := Assemble(ix, []string{"console"}, []string{}, []MemoryItem{{At: "2026-12-01T00:00:00Z", Note: "x"}}, 8)
	if p3.CacheWhy != "hit:精确键复用" {
		t.Fatalf("同键带新记忆账尾应精确命中: %q", p3.CacheWhy)
	}
	// 阈值热调门控（清缓存后重验——阈值只作用于相关性复用路径）：70 → 66.7 不再命中。
	clearPackCache291(t)
	SetCacheThreshold(70)
	if p := Assemble(ix, []string{"console"}, []string{}, nil, 8); p.CacheWhy != "miss" {
		t.Fatalf("清缓存后首发应 miss: %q", p.CacheWhy)
	}
	p4 := Assemble(ix, []string{"console-ui"}, []string{}, nil, 8)
	if p4.CacheWhy != "miss" {
		t.Fatalf("阈值 70 下 66.7 不应复用: %q", p4.CacheWhy)
	}
}

func startsWithHitReuse(s string) bool {
	return len(s) >= 4 && s[:4] == "hit:"
}
