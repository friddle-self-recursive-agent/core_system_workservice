// provider_cache_test.go —— Provider 自动缓存退役（issue #449 / 2026-12-09 用户裁决）机械判别。
//
// 判据（逐条对应裁决验收项）：
//  1. provider-cache 无新增沉淀：Deposit 对缓存出处（含缺省）一律拒绝（ErrCacheDisabled）；
//  2. 旧缓存条目全部 stale：DisableProviderCache 标 stale，reason=disabled-by-decree-2026-12-09，
//     不删文件（证据留存），PromptSection 不再注入；
//  3. 手写/对话沉淀不受影响：origin=human/dialogue 照常 Deposit/注入，作废面不连坐；
//  4. 幂等：重复退役不覆盖首次失效因由。
package skill

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeposit_ProviderCacheDisabled(t *testing.T) {
	s := newTestStore(t)
	// 缺省 origin（历史调用方=缓存沉淀）必须拒绝。
	if _, err := s.Deposit(Entry{Name: "gh-audit", Provider: "gh", Body: "缓存步骤"}); !errors.Is(err, ErrCacheDisabled) {
		t.Fatalf("缺省 origin 的缓存沉淀必须拒绝(ErrCacheDisabled)，got %v", err)
	}
	// 显式 origin=provider-cache 同样拒绝。
	if _, err := s.Deposit(Entry{Name: "gh-audit-2", Origin: OriginProviderCache, Provider: "gh", Body: "缓存步骤"}); !errors.Is(err, ErrCacheDisabled) {
		t.Fatalf("origin=provider-cache 必须拒绝(ErrCacheDisabled)，got %v", err)
	}
	// 目录零新增（拒绝发生在落盘前）。
	ents, _ := os.ReadDir(s.Dir)
	if len(ents) != 0 {
		t.Fatalf("缓存退役后不应产生新沉淀文件，got %d", len(ents))
	}
}

func TestDisableProviderCache_StalesLegacyOnly(t *testing.T) {
	s := newTestStore(t)
	// 构造遗留条目直接落盘（退役后 Deposit 不再能造缓存，这里模拟已沉淀历史文件）。
	for _, e := range []Entry{
		{Name: "legacy-a", Provider: "gh", Origin: OriginProviderCache, ProviderRv: 3, CachedAt: "2026-12-01T00:00:00Z", Body: "旧缓存步骤 A"},
		{Name: "legacy-b", Provider: "mail", Origin: OriginProviderCache, ProviderRv: 1, CachedAt: "2026-12-01T00:00:00Z", Body: "旧缓存步骤 B"},
		{Name: "human", Origin: OriginHuman, Body: "人写的步骤"},
		{Name: "dialogue", Origin: OriginDialogue, Body: "对话沉淀的步骤"},
	} {
		if _, err := s.Save(e); err != nil {
			t.Fatalf("prepare %s: %v", e.Name, err)
		}
	}
	n, err := s.DisableProviderCache()
	if err != nil {
		t.Fatalf("DisableProviderCache: %v", err)
	}
	if n != 2 {
		t.Fatalf("应正好退役 2 条缓存，got %d", n)
	}
	for _, name := range []string{"legacy-a", "legacy-b"} {
		e, err := s.Get(name)
		if err != nil {
			t.Fatalf("Get %s: %v", name, err)
		}
		if !e.Stale || e.StaleReason != StaleDisabled || e.StaleAt == "" {
			t.Fatalf("%s 退役标记不完整: %+v", name, e)
		}
		if e.StaleReason != "disabled-by-decree-2026-12-09" {
			t.Fatalf("退役因由词形应为 disabled-by-decree-2026-12-09，got %q", e.StaleReason)
		}
	}
	for _, name := range []string{"human", "dialogue"} {
		e, err := s.Get(name)
		if err != nil {
			t.Fatalf("Get %s: %v", name, err)
		}
		if e.Stale || e.StaleReason != "" {
			t.Fatalf("手写/对话沉淀不得连坐: %+v", e)
		}
	}
	// 文件都在（证据留存，不删）。
	for _, name := range []string{"legacy-a", "legacy-b", "human", "dialogue"} {
		if _, err := os.Stat(filepath.Join(s.Dir, name+".md")); err != nil {
			t.Fatalf("退役不应删文件 %s: %v", name, err)
		}
	}
	// 幂等：再退役一次零条，首次因由保留。
	if n2, _ := s.DisableProviderCache(); n2 != 0 {
		t.Fatalf("重复退役应 0 条，got %d", n2)
	}
	if e, _ := s.Get("legacy-a"); e.StaleReason != StaleDisabled {
		t.Fatalf("首次因由应保留，got %q", e.StaleReason)
	}
}

func TestPromptSection_AfterDisable_OnlyHandWritten(t *testing.T) {
	s := newTestStore(t)
	for _, e := range []Entry{
		{Name: "cached", Provider: "gh", Origin: OriginProviderCache, Body: "旧缓存步骤"},
		{Name: "hand", Origin: OriginHuman, Body: "手写步骤"},
		{Name: "dialog", Origin: OriginDialogue, Body: "对话步骤"},
	} {
		if _, err := s.Save(e); err != nil {
			t.Fatalf("prepare %s: %v", e.Name, err)
		}
	}
	if _, err := s.DisableProviderCache(); err != nil {
		t.Fatalf("DisableProviderCache: %v", err)
	}
	sec := s.PromptSection(2000)
	if strings.Contains(sec, "cached") || strings.Contains(sec, "旧缓存步骤") {
		t.Fatalf("退役缓存不得注入 ContextPack:\n%s", sec)
	}
	for _, token := range []string{"hand", "手写步骤", "dialog", "对话步骤"} {
		if !strings.Contains(sec, token) {
			t.Fatalf("手写/对话技能必须继续注入(缺 %q):\n%s", token, sec)
		}
	}
}

func TestDeposit_HandWrittenStillWorks(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Deposit(Entry{Name: "hand-written", Origin: OriginHuman, Body: "人写的"}); err != nil {
		t.Fatalf("手写条目应允许: %v", err)
	}
	if _, err := s.Deposit(Entry{Name: "dialog", Origin: OriginDialogue, Body: "对话沉淀"}); err != nil {
		t.Fatalf("对话条目应允许: %v", err)
	}
	// 手写/对话条目不因 Provider 变更作废（不是 Provider 派生品）。
	if n, _ := s.InvalidateProvider("gh", 9, StaleProviderChanged); n != 0 {
		t.Fatalf("手写/对话条目不连坐 Provider 作废，got %d", n)
	}
}
