// skill_cache.go —— Provider 契约变更 → Skill 缓存作废（provider.md 规则 8 的运行时落点）。
//
// 设计依据（core_system/concepts/provider.md §6 规则 8）：
//
//	能力→Provider→Skill 缓存……**Provider 契约变更/版本升级 → 对应 Skill 默认作废**
//	（Skill 是缓存不是真相）。
//
// 落点选择：Provider 是文档对象，它的契约变更只有一条可见通道——`SystemChannel`（apply 入库必发，
// schemes dispatch 表同源）。因此本文件订阅 `SystemChannel`，按 `involved=Provider/<scope>/<name>`
// 认出 Provider 变更，调 skill.FileStore.InvalidateProvider 把该 Provider 名下的缓存条目标 stale
// （不删文件、保留证据；PromptSection 立即停止注入过期经验）。
//
// 为什么 rv 传 0（全量作废而非按版本比对）：事件载荷不带 Provider 的新 resourceVersion，而
// 「任何一次 Provider apply 都是一次契约变更」——按 Provider 粒度全量作废是保守且正确的口径
// （宁可多沉淀一次，也不拿旧契约的经验指导执行）。要精确到版本时，把 rv 从 event 载荷补齐即可
// （InvalidateProvider 的 rv>0 分支已备）。
package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/skill"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// providerRefName 从 involvedRef 取 Provider 名（`Provider/<scope>/<name>`）。
// 非 Provider 主体/段数不足=不命中（零动作，不误伤别的对象类型）。
func providerRefName(involved string) (string, bool) {
	parts := strings.Split(strings.TrimSpace(involved), "/")
	if len(parts) != 3 || parts[0] != schemelib.KindProvider {
		return "", false
	}
	name := strings.TrimSpace(parts[2])
	if name == "" {
		return "", false
	}
	return name, true
}

// startSkillCacheInvalidation 订阅 Provider 契约变更并作废其 Skill 缓存（缓存目录未接线=零动作）。
// 旁路面：写失败只记日志，不阻断运行环（缓存失效失败的最坏后果=多注入一次旧经验，可重试）。
func startSkillCacheInvalidation(ctx context.Context, bus *eventbus.Bus, store *skill.FileStore) {
	if bus == nil || store == nil || !store.Configured() {
		return
	}
	ch, cancel := bus.Subscribe(schemelib.EventTypeSystemChannel)
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-ch:
				if !ok {
					return
				}
				name, hit := providerRefName(ev.Involved)
				if !hit {
					continue
				}
				n, err := store.InvalidateProvider(name, 0, skill.StaleProviderChanged)
				if err != nil {
					fmt.Fprintf(os.Stderr, "cored: Provider %s 契约变更后 Skill 缓存作废失败: %v\n", name, err)
					continue
				}
				if n > 0 {
					fmt.Fprintf(os.Stderr, "cored: Provider %s 契约变更 → %d 条 Skill 缓存作废（provider.md 规则 8，证据留存）\n", name, n)
				}
			}
		}
	}()
}
