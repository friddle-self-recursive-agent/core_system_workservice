// provider_cache.go —— 能力→Provider→Skill 缓存（provider.md 规则 8 / skill.md 来源二）。
//
// 2026-12-09 用户裁决（issue #449）：「skill 的 Provider 自动缓存没有认真做好——先直接
// disable；大部分服务能力改由 Provider 直供」。本文件保留缓存出处词形/读面与**一次性退役**
// 能力，但**自动沉淀通路整体停用**：
//
//   - Deposit 对 origin=provider-cache 的调用一律拒绝（装配面/调用面断开；不删文件，已沉淀
//     条目与证据留存）；
//   - DisableProviderCache 启动时把现存 origin=provider-cache 条目全部标 stale
//     （reason=disabled-by-decree-2026-12-09），PromptSection 随即停止注入；
//   - 手写/对话沉淀（origin=human/dialogue/空且非缓存条目）**不受影响**——不是 Provider 派生品；
//   - Provider 直供（workflow/agent 按 Provider 对象 baseUrl/model/工具声明直连）承载服务能力，
//     后续是否重做缓存按 provider.md 规则 8 新开设计文档再议。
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
	StaleProviderChanged = "provider-rv-changed"           // Provider 契约变更/版本升级（规则 8）
	StaleTTLExpired      = "ttl-expired"                   // 缓存 TTL 到期（后续接 --skill-ttl）
	StaleDisabled        = "disabled-by-decree-2026-12-09" // #449 用户裁决：缓存退役（先 disable）
)

// ErrCacheDisabled 自动缓存已按 #449 裁决停用；Deposit 对缓存出处一律拒绝，不产生新沉淀。
var ErrCacheDisabled = errors.New("skill: Provider 自动缓存已按 2026-12-09 裁决停用（#449，改由 Provider 直供）")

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

// Deposit SKILL.md 落盘（手写/对话沉淀通路）。
//
// 2026-12-09 裁决（#449）：自动缓存停用。origin=provider-cache（含缺省——历史调用方缺省
// 即缓存沉淀）一律拒绝，不再产生新缓存、也不允许「重新沉淀=复活」；手写/对话条目（origin=
// human/dialogue，显式）不受影响，照常落盘。
func (s *FileStore) Deposit(e Entry) (*Entry, error) {
	if !s.Configured() {
		return nil, errors.New("skill: 缓存目录未接线（--skills-dir 缺席）")
	}
	if e.Origin == "" || e.Origin == OriginProviderCache {
		return nil, fmt.Errorf("%w: 拒绝 origin=%q 的缓存沉淀", ErrCacheDisabled, e.Origin)
	}
	return s.Save(e)
}

// DisableProviderCache #449 一次性退役：把现存 origin=provider-cache 条目全部标 stale（不删
// 文件、证据留存；reason=disabled-by-decree-2026-12-09），PromptSection 随即停止注入。手写/
// 对话沉淀（origin=human/dialogue）不动；已 stale 的条目不覆盖首次失效因由（幂等）。
// 返回本次新标 stale 的条数。
func (s *FileStore) DisableProviderCache() (int, error) {
	if !s.Configured() {
		return 0, nil
	}
	rows, err := s.List()
	if err != nil {
		return 0, err
	}
	at := s.nowRFC()
	n := 0
	for _, e := range rows {
		if e.ParseError != "" || e.Stale || e.Origin != OriginProviderCache {
			continue
		}
		e.Stale, e.StaleReason, e.StaleAt = true, StaleDisabled, at
		e.UpdatedAt = at
		if _, err := s.Save(e); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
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
