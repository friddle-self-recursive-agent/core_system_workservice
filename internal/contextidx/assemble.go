// assemble.go —— agent 执行上下文装配器（#198 五维总账落地：2026-11-30 用户令「每一次
// agent 执行都用 RAG 做上下文缓存装配：ref docType 概念、ref 其他 session 记忆、global rule」）。
//
// Only immutable candidate anchors are shared. Private memory and the rendered prompt belong to the caller.
package contextidx

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/promptrule"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// ChunkRef 装配包内文档锚行（kind/scope/name+score+why——run 视图据此展示「检索了什么」）。
// #208-B 三要素：注入形态升级为 id+title+brief——agent 拿到 id/title/brief 后可用
// context.find 只读工具调全文，不靠猜。
type ChunkRef struct {
	Kind          string  `json:"kind"`
	Scope         string  `json:"scope,omitempty"`
	Name          string  `json:"name"`
	Title         string  `json:"title,omitempty"`
	Brief         string  `json:"brief,omitempty"`
	Score         float64 `json:"score,omitempty"`
	Why           string  `json:"why,omitempty"`
	ReferenceOnly bool    `json:"referenceOnly,omitempty"`
	DocScope      string  `json:"docScope,omitempty"`
}

// MemoryItem session 记忆召回行（session_writeback 投影同形——调用方从存储层取）。
// #217 结构化改动账三词随行：filesTouched[]/verdict/lessons[]（空=诚实缺席不编造）。
type MemoryItem struct {
	At           string   `json:"at,omitempty"`
	Resource     string   `json:"resource,omitempty"`
	Subject      string   `json:"subject,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Note         string   `json:"note,omitempty"`
	FilesTouched []string `json:"filesTouched,omitempty"`
	Verdict      string   `json:"verdict,omitempty"`
	Lessons      []string `json:"lessons,omitempty"`
}

// Pack 一次装配产物（payload 形态——spawn 桥直接塞 payload["contextPack"]）。
type Pack struct {
	GraphHashes map[string]string `json:"-"` // Request-local Graphiti projection only.
	CacheKey    string            `json:"cacheKey"`
	CacheWhy    string            `json:"cacheWhy,omitempty"` // 命中形态（#291 根因⑤：hit:精确键复用/hit:相关性复用/miss/degraded——装配日志可观测命中率）
	Tags        []string          `json:"tags,omitempty"`
	DocTypes    []string          `json:"docTypes,omitempty"`
	Chunks      []ChunkRef        `json:"chunks,omitempty"`
	Concepts    []ChunkRef        `json:"concepts,omitempty"`
	Rules       []ChunkRef        `json:"rules,omitempty"`
	Memories    []MemoryItem      `json:"memories,omitempty"`
	Prompt      string            `json:"prompt"`
	Degraded    bool              `json:"degraded"`
	GeneratedAt time.Time         `json:"generatedAt"`
}

// packCache ② 装包缓存（并发安全；键含索引 version——索引推进键变即失效，旧项由容量上限清）。
// 2026-12-01 用户裁决升级：缓存触发不只有键全等一条路——**tag×tag 相关性匹配，多 tag 算整体
// 相关性 ≥ 阈值即复用**（阈值后续由定时分析 workflow 经 runtime.ctxPackCache/POST
// /v1/context/cache-tune 热调）。docTypes/索引版本仍须全等（动态面不参与模糊匹配）。
// #291 根因⑤：键去时间化（不含记忆账尾——~4 分钟翻新使代内缓存全失效）。
var packCache sync.Map // SHA-256 of index identity, revision, budget, tags, types, grants and ranking hints.

const packCacheMax = 128

// cacheEntry 缓存行（tag 形态在账——相关性复用要反查 tag 集，裸键不可判）。
type cacheEntry struct {
	tags                    []string
	docTypes                []string
	ver                     int64
	indexID                 uint64
	k                       int
	restricted              bool
	key                     string
	chunks, concepts, rules []ChunkRef
	generated               time.Time
}

// cacheThreshold tag×tag 整体相关性复用门槛（∈[0,100]；默认 80）。定时分析 workflow 热调口：
// contextidx.SetCacheThreshold / scheme runtime.ctxPackCache.relevanceThreshold（每装配热读）。
var cacheThreshold atomic.Int64

// cacheTuned 运行时已热调标记（POST /v1/context/cache-tune 置位——scheme 缺省热读让位，
// 定时分析 workflow 的调优不被 scheme 静态值覆盖；重启回落 scheme 形态）。
var cacheTuned atomic.Bool

func init() { cacheThreshold.Store(80) }

// SetCacheThreshold 热调复用门槛。
func SetCacheThreshold(v int) {
	if v < 0 {
		return
	}
	cacheThreshold.Store(int64(v))
}

// TuneCacheThreshold 运行时热调（置已调标记——scheme 缺省热读不再覆盖）。
func TuneCacheThreshold(v int) {
	SetCacheThreshold(v)
	cacheTuned.Store(true)
}

// CacheTuned 运行时是否已热调（读面）。
func CacheTuned() bool { return cacheTuned.Load() }

// CacheThreshold 当前复用门槛（读面）。
func CacheThreshold() int { return int(cacheThreshold.Load()) }

// tagRelativity tag×tag 整体相关性 ∈[0,100]（2026-12-01 用户裁决形态）：每侧逐 tag 取对侧
// 最佳单对亲和（tagAffinity——同 tag=100、连字符段 Dice 邻近），两侧均值取整体；完全同集=100。
func tagRelativity(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	best := func(x string, set []string) float64 {
		var m float64
		for _, y := range set {
			if v := tagAffinity(x, y); v > m {
				m = v
			}
		}
		return m
	}
	sum := 0.0
	for _, x := range a {
		sum += best(x, b)
	}
	for _, y := range b {
		sum += best(y, a)
	}
	return sum / float64(len(a)+len(b))
}

// DeriveTags 面判别形态（#193 前置：issue/上下文文本 → 面标签）。
// 规则=关键词命中即归面：ui（界面/前端/布局/样式/丑…）优先，其次 docs（文档/描述/规则），
// 缺省=engine。返回 tagSig 形态（裸 tag——find 查询形态兼容）。
func DeriveTags(text string) []string {
	t := strings.ToLower(text)
	var out []string
	hit := func(ws ...string) bool {
		for _, w := range ws {
			if strings.Contains(t, w) {
				return true
			}
		}
		return false
	}
	if hit("ui", "界面", "前端", "布局", "样式", "css", "页面", "丑", "按钮", "tab", "padding", "截图") {
		out = append(out, "ui")
	}
	if hit("文档", "docs", "描述", "规则", "概念", "markdown") {
		out = append(out, "docs")
	}
	if len(out) == 0 {
		out = append(out, "engine")
	}
	return out
}

// hitRefs TopK 检索 → 锚行（截断 k，复用 Find 的确定性排序；#208-B 附 title+brief）。
var promptSecretKV = regexp.MustCompile(`(?i)((?:api[_-]?key|apikey|access[_-]?token|auth[_-]?token|secret|password|passwd|token|密码|口令)\s*[:=：]\s*["']?)([A-Za-z0-9._~+/=-]{6,})`)

func redactPromptText(s string) string {
	if s == "" {
		return s
	}
	return promptSecretKV.ReplaceAllString(s, "${1}[REDACTED]")
}

func hitRefs(ix *Index, q FindQuery, k int) []ChunkRef {
	hits := ix.Find(q)
	if len(hits) > k {
		hits = hits[:k]
	}
	out := make([]ChunkRef, 0, len(hits))
	for _, h := range hits {
		out = append(out, ChunkRef{Kind: h.Doc.Kind, Scope: h.Doc.Scope, Name: h.Doc.Name,
			Title: redactPromptText(anchorTitle(h.Doc)), Brief: briefOf(redactPromptText(h.Doc.Digest)), Score: Round1(h.Score), Why: h.Why,
			ReferenceOnly: h.Doc.ReferenceOnly, DocScope: h.Doc.DocScope})
	}
	return out
}

// anchorTitle 锚行标题形态（空=回落 name；与 name 全等时省略——不重复占注入行宽）。
func anchorTitle(d Doc) string {
	if d.Title == "" || d.Title == d.Name {
		return ""
	}
	return d.Title
}

// briefOf 简要描述截断（60 rune 上限——注入行宽有界；末尾截断形态 …）。
func briefOf(digest string) string {
	d := strings.TrimSpace(digest)
	if d == "" {
		return ""
	}
	r := []rune(d)
	if len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return d
}

// docTypeConcepts ③ docType 概念检索：每 docType 名做关键词检索，取首个 Doc 命中为概念锚。
func docTypeConcepts(ix *Index, docTypes []string, perType int) []ChunkRef {
	seen := map[string]bool{}
	out := make([]ChunkRef, 0, len(docTypes))
	for _, dt := range docTypes {
		if dt == "" || seen[dt] {
			continue
		}
		seen[dt] = true
		for _, r := range hitRefs(ix, FindQuery{Q: dt, K: perType}, perType) {
			if r.ReferenceOnly {
				continue
			}
			ln := strings.ToLower(r.Name)
			if strings.Contains(ln, strings.ToLower(dt)) || r.Score >= 20 {
				out = append(out, r)
				break
			}
		}
	}
	return out
}

// ruleRefs ⑤ 规则文档检索：q=rule 命中且名字含 rule 族形态。
func ruleRefs(ix *Index, k int) []ChunkRef {
	var out []ChunkRef
	for _, r := range hitRefs(ix, FindQuery{Q: "rule ux doc eng", K: k * 3}, k*3) {
		if r.ReferenceOnly {
			continue
		}
		ln := strings.ToLower(r.Name)
		if strings.Contains(ln, "rule") || strings.Contains(ln, "ux") || strings.Contains(ln, "eng") {
			out = append(out, r)
			if len(out) >= k {
				break
			}
		}
	}
	return out
}

// anchorWord 单锚注入形态（#208-B 三要素：id · title（score）——brief；全文用 context.find 调）。
func anchorWord(prefix string, c ChunkRef) string {
	var b strings.Builder
	if prefix != "" {
		b.WriteString(prefix)
		b.WriteString("/")
	}
	b.WriteString(c.Name)
	if c.Title != "" {
		b.WriteString(" ·")
		b.WriteString(c.Title)
	}
	if c.Brief != "" {
		b.WriteString("（")
		b.WriteString(c.Brief)
		b.WriteString("）")
	}
	return b.String()
}

// buildPrompt 注入段拼装（确定性中文人话——执行 agent 直接可读）。
func buildPrompt(p *Pack) string {
	var b strings.Builder
	b.WriteString("【装配上下文·ContextPack（RAG 检索，缓存形态 cacheKey=")
	b.WriteString(p.CacheKey)
	b.WriteString("）·全文用 context.find 按查】\n")
	// 行为规则随提示词下发（单一真相源=promptrule）：回答先过 ref 冲突判定，无冲突才写入；
	// bug 处置文档先行（R-DOC-12）——执行体处理 bug 报告同一顺序（#448）。
	b.WriteString(promptrule.AnswerRefConflictRule())
	b.WriteString(promptrule.BugFirstDocRule())
	if p.Degraded {
		b.WriteString("（索引缺席或零命中——降级装配，不编造内容）\n")
	}
	var docs, refs []ChunkRef
	for _, c := range p.Chunks {
		if c.ReferenceOnly {
			refs = append(refs, c)
		} else {
			docs = append(docs, c)
		}
	}
	if len(docs) > 0 {
		b.WriteString("【相关文档·id 标题 简述】\n")
		for _, c := range docs {
			b.WriteString("- ")
			b.WriteString(anchorWord("", c))
			b.WriteString("\n")
		}
	}
	if len(refs) > 0 {
		b.WriteString("【参考资料（仅参考，不是需求或验收依据）·id 标题 简述】\n")
		for _, c := range refs {
			b.WriteString("- [仅参考] ")
			b.WriteString(anchorWord("", c))
			b.WriteString("\n")
		}
	}
	if len(p.Concepts) > 0 {
		b.WriteString("【docType 概念·id 标题 简述】\n")
		for _, c := range p.Concepts {
			b.WriteString("- ")
			b.WriteString(anchorWord(c.Kind, c))
			b.WriteString("\n")
		}
	}
	if len(p.Rules) > 0 {
		b.WriteString("【规则文档（动手前对照）·id 标题 简述】\n")
		for _, c := range p.Rules {
			b.WriteString("- ")
			b.WriteString(anchorWord("", c))
			b.WriteString("\n")
		}
	}
	if len(p.Memories) > 0 {
		b.WriteString("【历史记忆（session_writeback 召回）】\n")
		for _, m := range p.Memories {
			b.WriteString("- " + m.At + " " + m.Resource)
			if len(m.Tags) > 0 {
				b.WriteString(" [" + strings.Join(m.Tags, ",") + "]")
			}
			// #217 改动账三词随记忆行注入（verdict/filesTouched/lessons 在册才拼——零词不占行宽）
			if m.Verdict != "" {
				b.WriteString(" verdict=" + m.Verdict)
			}
			if len(m.FilesTouched) > 0 {
				b.WriteString(" files=[" + strings.Join(m.FilesTouched, ",") + "]")
			}
			if len(m.Lessons) > 0 {
				b.WriteString(" lessons=[" + strings.Join(m.Lessons, ";") + "]")
			}
			if m.Note != "" {
				b.WriteString(" " + m.Note)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// Assemble 一次装配（①③⑤检索 + ④记忆拼装 + ②缓存）。
// ix=nil → Degraded 空包（不 panic 不编造）；memories 可 nil（无记忆账=降级形态）。
func Assemble(ix *Index, tags, docTypes []string, memories []MemoryItem, k int) *Pack {
	return assemble(ix, tags, docTypes, memories, k, nil, nil)
}

// AssembleAllowed restricts every source before ranking. Empty grants yield no candidates.
func AssembleAllowed(ix *Index, tags []string, grants []string, k int) *Pack {
	return AssembleRanked(ix, tags, grants, k, nil)
}
func grantKeys(grants []string) map[string]bool {
	allowed := make(map[string]bool)
	for _, ref := range grants {
		allowed[ref] = true
		if tail, ok := strings.CutPrefix(ref, "DesignDoc/"); ok {
			repo, path, valid := strings.Cut(tail, "/")
			if valid && repo != "" && path != "" && repo == strings.TrimSpace(repo) {
				allowed[docKey(schemelib.KindDoc, DesignDocScope(repo), path)] = true
			}
		}
	}
	return allowed
}
func AssembleRanked(ix *Index, tags, grants []string, k int, favored []string) *Pack {
	return assemble(ix, tags, nil, nil, k, grantKeys(grants), grantKeys(favored))
}

// AssembleUnrestricted ranks the whole index with no grant set. grants=nil 语义对齐
// FindQuery.Allowed（nil=不设限）——授权边界由调用方（会话可见性）先行收口，白名单
// 只该承载比索引更窄的真实边界（2026-12-25 sc-20261224-142217-2830 实证：拿模式自带
// 资料当 grant 会把领域在册资料整体挡在 pack 外，回答只剩连环反问）。
func AssembleUnrestricted(ix *Index, tags []string, k int, favored []string) *Pack {
	return assemble(ix, tags, nil, nil, k, nil, grantKeys(favored))
}

func assemble(ix *Index, tags, docTypes []string, memories []MemoryItem, k int, allowed, favored map[string]bool) *Pack {
	if k <= 0 {
		k = 8
	}
	tags, docTypes = slices.Clone(tags), slices.Clone(docTypes)
	sort.Strings(tags)
	sort.Strings(docTypes)
	var id uint64
	var ver int64
	if ix != nil {
		id = ix.cacheID
		ver = ix.Version()
	}
	raw, _ := json.Marshal([]any{id, ver, k, tags, docTypes, allowed, favored})
	key := fmt.Sprintf("%x", sha256.Sum256(raw))
	ctxAssembleTotal.Add(1)
	p := &Pack{CacheKey: key, Tags: tags, DocTypes: docTypes, Memories: memories}
	var best *cacheEntry
	if cached, ok := packCache.Load(key); ok {
		best = cached.(*cacheEntry)
		p.CacheWhy = "hit:精确键复用"
		ctxHitExactTotal.Add(1)
	} else if th := CacheThreshold(); th > 0 && ix != nil && len(tags) > 0 && allowed == nil {
		var bestRel float64
		packCache.Range(func(_, v any) bool {
			e := v.(*cacheEntry)
			if e.restricted || e.indexID != id || e.ver != ver || e.k != k || !slices.Equal(e.docTypes, docTypes) {
				return true
			}
			rel := tagRelativity(tags, e.tags)
			if rel >= float64(th) && (best == nil || rel > bestRel || rel == bestRel && e.key < best.key) {
				best, bestRel = e, rel
			}
			return true
		})
		if best != nil {
			p.CacheWhy = fmt.Sprintf("hit:tag×tag %.0f ≥ %d", bestRel, th)
			ctxHitRelTotal.Add(1)
		}
	}
	if best == nil {
		ctxMissTotal.Add(1)
		p.CacheWhy = "miss"
		best = &cacheEntry{restricted: allowed != nil, indexID: id, ver: ver, k: k, key: key, generated: time.Now().UTC(), tags: slices.Clone(tags), docTypes: slices.Clone(docTypes)}
		if ix != nil {
			best.chunks = hitRefs(ix, FindQuery{Tags: tags, K: k, Allowed: allowed, Favored: favored}, k)
			if allowed == nil {
				best.concepts = docTypeConcepts(ix, docTypes, 2)
				best.rules = ruleRefs(ix, 5)
			} else {
				best.rules = hitRefs(ix, FindQuery{Q: "rule", K: 5, Allowed: allowed}, 5)
				best.concepts = hitRefs(ix, FindQuery{Q: "concept", K: 2, Allowed: allowed}, 2)
			}
		}
		cachePack(key, best)
	}
	p.GeneratedAt = best.generated
	p.Chunks, p.Rules, p.Concepts = slices.Clone(best.chunks), slices.Clone(best.rules), slices.Clone(best.concepts)
	p.Degraded = len(p.Chunks)+len(p.Rules)+len(p.Concepts)+len(memories) == 0
	if p.Degraded && p.CacheWhy == "miss" {
		p.CacheWhy = "degraded"
		ctxDegradedTotal.Add(1)
	}
	p.Prompt = buildPrompt(p)
	return p
}

// RangeCacheEntries 缓存行枚举（读面统计用——f 返回 false 即止）。
func RangeCacheEntries(f func() bool) {
	packCache.Range(func(_, _ any) bool { return f() })
}

// #294-4 装配命中率计数器（进程内原子账——生产不可观测的读面半边：cacheWhy 此前只落
// 装配日志与 pack 形态，无 /v1 统计行=命中率修复效果无法用生产数据验证）。
var (
	ctxAssembleTotal atomic.Int64 // Assemble 总调用数
	ctxHitExactTotal atomic.Int64 // hit:精确键复用
	ctxHitRelTotal   atomic.Int64 // hit:tag×tag 相关性复用
	ctxMissTotal     atomic.Int64 // miss（新装配）
	ctxDegradedTotal atomic.Int64 // degraded（索引缺席半降级/全空降级）
)

// ContextCacheStats 装配命中率统计快照（进程启动以来累计；/v1/context/cache-tune 读面输出）。
func ContextCacheStats() map[string]int64 {
	return map[string]int64{
		"assembles": ctxAssembleTotal.Load(),
		"hitExact":  ctxHitExactTotal.Load(),
		"hitRelev":  ctxHitRelTotal.Load(),
		"miss":      ctxMissTotal.Load(),
		"degraded":  ctxDegradedTotal.Load(),
	}
}

func cachePack(key string, e *cacheEntry) {
	packCache.Store(key, e)
	n := 0
	packCache.Range(func(_, _ any) bool {
		n++
		return true
	})
	if n > packCacheMax {
		packCache.Range(func(k, _ any) bool {
			packCache.Delete(k)
			return false // 删一个即止
		})
	}
}

// AnchorsByKind ④扩展：按 kind 枚举在册对象锚（Provider/ConnectorOps/设计文档 ref 等
// 装配维度——确定性名字序，k 截断）。kind 零命中=空（不编造）。
func (ix *Index) AnchorsByKind(kind string, k int) []ChunkRef {
	if ix == nil || k <= 0 {
		return nil
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	var out []ChunkRef
	for key, d := range ix.docs {
		if k2, _, _ := splitKey(key); k2 == kind {
			out = append(out, ChunkRef{Kind: kind, Scope: d.Scope, Name: d.Name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	if len(out) > k {
		out = out[:k]
	}
	return out
}

// splitKey "kind/scope/name" 形态拆解（缓存键拼装侧同源形态）。
func splitKey(key string) (kind, scope, name string) {
	parts := strings.SplitN(key, "/", 3)
	switch len(parts) {
	case 3:
		return parts[0], parts[1], parts[2]
	case 2:
		return parts[0], "", parts[1]
	default:
		return key, "", ""
	}
}
