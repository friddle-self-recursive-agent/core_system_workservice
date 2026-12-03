// provider_cache_test.go —— 能力→Provider→Skill 缓存（provider.md 规则 8）机械判别。
//
// 判据（逐条对应设计规则）：
//  1. 沉淀幂等：同一 Provider+op 重复成功调用只刷新同名缓存，不增殖文件；
//  2. 出处不可缺：origin=provider-cache 必须带 provider（否则无法按契约变更作废）；
//  3. 契约变更作废：Provider rv 变大 → 老于新 rv 的缓存标 stale，且**不删文件**（证据留存）；
//  4. 失效不注入：stale 条目不出现在 PromptSection（缓存不是真相）；
//  5. 手写不连坐：origin=dialogue/human 的条目不被 Provider 变更作废；
//  6. 重新沉淀=复活：覆盖同名条目时 stale 清零。
package skill

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCacheNameFor_Stable(t *testing.T) {
	cases := []struct{ provider, op, want string }{
		{"browser-headless", "screenshot", "browser-headless-screenshot"},
		{"Browser Headless", "screenshot@127.0.0.1:9223", "browser-headless-screenshot-127-0-0-1-9223"},
		{"gh", "", "gh"},
		{"", "audit", "provider-audit"},
	}
	for _, c := range cases {
		if got := CacheNameFor(c.provider, c.op); got != c.want {
			t.Fatalf("CacheNameFor(%q,%q)=%q want %q", c.provider, c.op, got, c.want)
		}
	}
	// 幂等锚：同输入恒同名（重复成功调用不产生第二份缓存）。
	if CacheNameFor("gh", "repo-push") != CacheNameFor("gh", "repo-push") {
		t.Fatal("CacheNameFor 必须确定")
	}
}

func TestDeposit_IdempotentAndRevive(t *testing.T) {
	s := newTestStore(t)
	name := CacheNameFor("browser-headless", "screenshot")
	e1, err := s.Deposit(Entry{Name: name, Provider: "browser-headless", SourceOps: "screenshot",
		ProviderRv: 3, When: "前端验收", Body: "1. 起渲染面\n2. 截图"})
	if err != nil {
		t.Fatalf("Deposit: %v", err)
	}
	if e1.Origin != OriginProviderCache || e1.ProviderRv != 3 || e1.CachedAt == "" {
		t.Fatalf("沉淀出处不完整: %+v", e1)
	}
	// 重复成功调用：同名覆盖，文件数不变，正文刷新。
	e2, err := s.Deposit(Entry{Name: name, Provider: "browser-headless", SourceOps: "screenshot",
		ProviderRv: 3, Body: "1. 起渲染面\n2. 全页截图（waitMs=800）"})
	if err != nil {
		t.Fatalf("Deposit 二次: %v", err)
	}
	if !strings.Contains(e2.Body, "waitMs") {
		t.Fatalf("二次沉淀未刷新正文: %q", e2.Body)
	}
	ents, _ := os.ReadDir(s.Dir)
	if len(ents) != 1 {
		t.Fatalf("幂等沉淀应只有 1 个文件，got %d", len(ents))
	}
	// 作废后重新沉淀=复活。
	if _, err := s.InvalidateProvider("browser-headless", 4, StaleProviderChanged); err != nil {
		t.Fatalf("Invalidate: %v", err)
	}
	got, _ := s.Get(name)
	if !got.Stale {
		t.Fatal("契约变更后应为 stale")
	}
	rev, err := s.Deposit(Entry{Name: name, Provider: "browser-headless", SourceOps: "screenshot",
		ProviderRv: 4, Body: "1. 新版工具栏截图"})
	if err != nil {
		t.Fatalf("复活沉淀: %v", err)
	}
	if rev.Stale || rev.StaleReason != "" || rev.ProviderRv != 4 {
		t.Fatalf("重新沉淀应清 stale 并刷新 rv: %+v", rev)
	}
}

func TestDeposit_RequiresProviderForCacheOrigin(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Deposit(Entry{Name: "no-provider", Body: "x"}); err == nil {
		t.Fatal("origin=provider-cache 缺 provider 必须拒绝（否则无法按契约作废）")
	}
	// 手写条目（显式 origin=human）=合法。
	if _, err := s.Deposit(Entry{Name: "hand-written", Origin: OriginHuman, Body: "人写的"}); err != nil {
		t.Fatalf("手写条目应允许: %v", err)
	}
}

func TestInvalidateProvider_RvAndOrigin(t *testing.T) {
	s := newTestStore(t)
	mk := func(name, provider, origin string, rv int64) {
		t.Helper()
		if _, err := s.Deposit(Entry{Name: name, Provider: provider, Origin: origin, ProviderRv: rv, Body: "步骤"}); err != nil {
			t.Fatalf("prepare %s: %v", name, err)
		}
	}
	mk("old", "gh", OriginProviderCache, 3)     // 老于新契约 → 作废
	mk("new", "gh", OriginProviderCache, 9)     // 新于新契约 → 保留
	mk("dialogue", "gh", OriginDialogue, 3)     // 对话沉淀 → 不连坐
	mk("other", "mail", OriginProviderCache, 3) // 别的 Provider → 不动

	n, err := s.InvalidateProvider("gh", 5, StaleProviderChanged)
	if err != nil {
		t.Fatalf("InvalidateProvider: %v", err)
	}
	if n != 1 {
		t.Fatalf("应只作废 1 条（old），got %d", n)
	}
	check := func(name string, wantStale bool) {
		t.Helper()
		e, err := s.Get(name)
		if err != nil {
			t.Fatalf("Get %s: %v", name, err)
		}
		if e.Stale != wantStale {
			t.Fatalf("%s stale=%v want %v (reason=%q)", name, e.Stale, wantStale, e.StaleReason)
		}
		if wantStale && (e.StaleReason != StaleProviderChanged || e.StaleAt == "") {
			t.Fatalf("%s 失效因由/时刻缺失: %+v", name, e)
		}
	}
	check("old", true)
	check("new", false)
	check("dialogue", false)
	check("other", false)

	// 幂等：再作废一次不重复计数（已 stale 不覆盖首次因由）。
	if n2, _ := s.InvalidateProvider("gh", 5, "ttl-expired"); n2 != 0 {
		t.Fatalf("重复作废应 0 条，got %d", n2)
	}
	if e, _ := s.Get("old"); e.StaleReason != StaleProviderChanged {
		t.Fatalf("首次失效因由应保留，got %q", e.StaleReason)
	}

	// 文件仍在（证据留存，不删）。
	if _, err := os.Stat(filepath.Join(s.Dir, "old.md")); err != nil {
		t.Fatalf("作废不应删文件: %v", err)
	}

	// rv<=0 = 全量作废该 Provider 的缓存。
	if n3, _ := s.InvalidateProvider("gh", 0, StaleProviderChanged); n3 != 1 {
		t.Fatalf("rv<=0 应作废剩余 1 条（new），got %d", n3)
	}
}

func TestPromptSection_SkipsStale(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Save(Entry{Name: "fresh", Body: "新鲜步骤"}); err != nil {
		t.Fatalf("save fresh: %v", err)
	}
	if _, err := s.Deposit(Entry{Name: "cached", Provider: "gh", ProviderRv: 1, Body: "缓存步骤"}); err != nil {
		t.Fatalf("deposit: %v", err)
	}
	if _, err := s.InvalidateProvider("gh", 2, StaleProviderChanged); err != nil {
		t.Fatalf("invalidate: %v", err)
	}
	sec := s.PromptSection(2000)
	if !strings.Contains(sec, "fresh") {
		t.Fatal("有效技能必须注入")
	}
	if strings.Contains(sec, "cached") || strings.Contains(sec, "缓存步骤") {
		t.Fatalf("失效缓存不得注入 ContextPack:\n%s", sec)
	}
}

func TestProviderSkills_ListsAll(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Deposit(Entry{Name: "a", Provider: "gh", ProviderRv: 1, Body: "1"}); err != nil {
		t.Fatalf("deposit a: %v", err)
	}
	if _, err := s.Deposit(Entry{Name: "b", Provider: "gh", ProviderRv: 1, Body: "2"}); err != nil {
		t.Fatalf("deposit b: %v", err)
	}
	if _, err := s.Deposit(Entry{Name: "c", Provider: "mail", ProviderRv: 1, Body: "3"}); err != nil {
		t.Fatalf("deposit c: %v", err)
	}
	rows, err := s.ProviderSkills("gh")
	if err != nil {
		t.Fatalf("ProviderSkills: %v", err)
	}
	if len(rows) != 2 || rows[0].Name != "a" || rows[1].Name != "b" {
		t.Fatalf("Provider 面应只列本 Provider 的缓存: %+v", rows)
	}
	if rows, _ := s.ProviderSkills("nope"); len(rows) != 0 {
		t.Fatalf("无出处应空集，got %d", len(rows))
	}
}
