// assemble291_test.go —— #291 根因⑤回归：contextPack cacheKey 去时间化 + CacheWhy 词形。
// 旧键含记忆账尾（~4 分钟翻新时间分量）→代内同输入缓存全失效；新键=tags#docTypes#ver，
// 记忆账尾变化不再翻键；CacheWhy=hit/miss/degraded 可观测。
package contextidx

import (
	"strings"
	"testing"
	"time"
)

func TestAssembleCacheKeyDeTemporalized(t *testing.T) {
	mem1 := []MemoryItem{{At: "2026-12-05T10:00:00Z", Resource: "core_system", Note: "n1"}}
	mem2 := []MemoryItem{{At: "2026-12-05T10:04:00Z", Resource: "core_system", Note: "n2"}} // 账尾翻新
	p1 := Assemble(nil, []string{"core_system"}, nil, mem1, 8)
	p2 := Assemble(nil, []string{"core_system"}, nil, mem2, 8)
	if p1.CacheKey != p2.CacheKey {
		t.Fatalf("记忆账尾翻新不应翻键: %q vs %q", p1.CacheKey, p2.CacheKey)
	}
	if strings.Contains(p1.CacheKey, "T") || strings.Contains(p1.CacheKey, "Z") {
		t.Fatalf("cacheKey 不应含时间分量: %q", p1.CacheKey)
	}
	// 代内第二次装配=精确键命中（旧实现此处恒 miss）。
	if p2.CacheWhy != "hit:精确键复用" {
		t.Fatalf("同键第二次装配应 hit，实际 %q", p2.CacheWhy)
	}
	if p2.GeneratedAt.Equal(time.Time{}) {
		t.Fatal("命中浅拷贝应保留 GeneratedAt 留痕")
	}
}

func TestAssembleCacheWhyWordForms(t *testing.T) {
	p := Assemble(nil, []string{"fresh-tag-291"}, nil, nil, 8)
	if p.CacheWhy != "degraded" {
		t.Fatalf("ix=nil∧无记忆=degraded，实际 %q", p.CacheWhy)
	}
	if !p.Degraded {
		t.Fatal("degraded 标注缺席")
	}
}
