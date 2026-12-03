// provider_cache.go —— 能力→Provider→Skill 缓存（provider.md 规则 8 / skill.md 来源二）。
//
// 设计依据（core_system/concepts/provider.md §6 规则 8）：
//
//	可复用的工具能力（验收截图/浏览器渲染/检索等）以 Provider 登记（本地工具 kind: generic，
//	connector 可空）；**首次成功调用后沉淀为 Skill**（注入提示+成功调用示例），workflow 验收
//	节点由 agent 直接调用该 skill（不即兴写命令）；**Provider 契约变更/版本升级 → 对应 Skill
//	默认作废**（Skill 是缓存不是真相）。
//
// 本文件只补「缓存出处 + 沉淀 + 作废」三件事，不动既有 SKILL.md 词形与手写/对话沉淀通路：
//
//   - 出处：Entry.Provider / SourceOps / ProviderRv / Origin / CachedAt（store.go 同族字段）；
//   - 沉淀：Deposit 按 name 幂等落盘（重复成功调用=刷新同名缓存，不增殖文件）；
//   - 作废：InvalidateProvider 把该 Provider 的缓存条目标 stale（**不删文件**——证据留存，
//     列表可见 stale+reason+at；PromptSection 跳过 stale，过期经验不再注入）；
//   - 读面：ProviderSkills 供控制台 Provider 面展示「这个能力沉淀了哪些技能」。
//
// 边界：手写/对话沉淀（origin 空或 dialogue/human）**不参与** Provider 变更自动失效——手写
// 经验不是 Provider 契约的派生品，作废它等于凭白丢知识。人工复核后仍可手动删除或重存。
package skill

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// 缓存出处词形（Entry.Origin）。
const (
	OriginProviderCache = "provider-cache" // 首次成功调用后自动沉淀（本文件负责）
	OriginDialogue      = "dialogue"       // 对话式沉淀（控制台「说需求建 skill」）
	OriginHuman         = "human"          // 人手写（含历史无 origin 的条目）
)

// 失效因由词形（Entry.StaleReason 前缀，便于机读归因）。
const (
	StaleProviderChanged = "provider-rv-changed" // Provider 契约变更/版本升级（规则 8）
	StaleTTLExpired      = "ttl-expired"         // 缓存 TTL 到期（后续接 --skill-ttl）
)

// DefaultCacheTTL 缓存条目缺省保留期（零值=不过期；TTL 判定由调用方按需开启）。
const DefaultCacheTTL = 30 * 24 * time.Hour

var slugInvalid = regexp.MustCompile(`[^a-z0-9]+`)

// nowRFC 当前时刻（RFC3339，UTC）——测试可注入 s.now，装配缺省=墙钟。
func (s *FileStore) nowRFC() string {
	if s.now != nil {
		return s.now().UTC().Format(time.RFC3339)
	}
	return time.Now().UTC().Format(time.RFC3339)
}

// CacheNameFor 由「Provider + op」派生稳定的缓存技能名（幂等锚：同一能力重复成功=同一文件）。
// 命名规则对齐 ValidName（小写字母数字连字符、≤64）——不合法输入退化为 provider 段。
func CacheNameFor(provider, op string) string {
	p := slugInvalid.ReplaceAllString(strings.ToLower(strings.TrimSpace(provider)), "-")
	o := slugInvalid.ReplaceAllString(strings.ToLower(strings.TrimSpace(op)), "-")
	p, o = strings.Trim(p, "-"), strings.Trim(o, "-")
	if p == "" {
		p = "provider"
	}
	if o == "" {
		return clipRunes(p, 64)
	}
	return clipRunes(p+"-"+o, 64)
}

// Deposit 沉淀一条 Provider 缓存技能（provider-cache）。
//
// 幂等口径：同名条目存在即覆盖——重复的成功调用只刷新「最后一次怎么用成的」，不增殖文件；
// 覆盖时清 stale（重新沉淀=复活，缓存重新变成真相）。origin 缺省 provider-cache，cachedAt
// 缺省当前时刻；Provider/SourceOps 为空=调用方未给出处，按手写条目落盘（不冒充缓存）。
func (s *FileStore) Deposit(e Entry) (*Entry, error) {
	if !s.Configured() {
		return nil, errors.New("skill: 缓存目录未接线（--skills-dir 缺席）")
	}
	e.Name = strings.TrimSpace(e.Name)
	if !ValidName(e.Name) {
		return nil, fmt.Errorf("%w: 缓存名只允许小写字母/数字/连字符（≤64）", ErrInvalid)
	}
	if e.Origin == "" {
		e.Origin = OriginProviderCache
	}
	if e.Origin == OriginProviderCache && strings.TrimSpace(e.Provider) == "" {
		return nil, fmt.Errorf("%w: origin=provider-cache 必须带 provider 出处（否则无法按契约变更作废）", ErrInvalid)
	}
	if e.CachedAt == "" {
		e.CachedAt = s.nowRFC()
	}
	// 重新沉淀=复活：旧失效标记清零（缓存重新可用），证据字段留最新。
	e.Stale, e.StaleReason, e.StaleAt = false, "", ""
	if strings.TrimSpace(e.Source) == "" {
		e.Source = "global"
	}
	return s.Save(e)
}

// InvalidateProvider Provider 契约变更/版本升级 → 该 Provider 沉淀的缓存默认作废（规则 8）。
//
// rv<=0 = 不比对版本，全量作废该 Provider 的缓存；rv>0 = 只作废 providerRv<rv 的（老于本次
// 契约的）。已 stale 的条目不动（幂等，不覆盖首次失效因由）。返回本次新作废条数。
func (s *FileStore) InvalidateProvider(provider string, rv int64, reason string) (int, error) {
	provider = strings.TrimSpace(provider)
	if !s.Configured() || provider == "" {
		return 0, nil
	}
	if strings.TrimSpace(reason) == "" {
		reason = StaleProviderChanged
	}
	rows, err := s.List()
	if err != nil {
		return 0, err
	}
	at := s.nowRFC()
	n := 0
	for _, e := range rows {
		if e.ParseError != "" || e.Stale || !strings.EqualFold(e.Provider, provider) {
			continue
		}
		if e.Origin != "" && e.Origin != OriginProviderCache {
			continue // 手写/对话沉淀不是缓存，不作废
		}
		if rv > 0 && e.ProviderRv >= rv {
			continue // 缓存比契约新（或同版）——不作废
		}
		e.Stale, e.StaleReason, e.StaleAt = true, reason, at
		e.UpdatedAt = at
		if _, err := s.Save(e); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// ProviderSkills 某 Provider 沉淀的技能（含已失效——控制台 Provider 面要看见「为什么不用了」）。
func (s *FileStore) ProviderSkills(provider string) ([]Entry, error) {
	provider = strings.TrimSpace(provider)
	if !s.Configured() || provider == "" {
		return []Entry{}, nil
	}
	rows, err := s.List()
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, 4)
	for _, e := range rows {
		if strings.EqualFold(e.Provider, provider) {
			out = append(out, e)
		}
	}
	return out, nil
}
