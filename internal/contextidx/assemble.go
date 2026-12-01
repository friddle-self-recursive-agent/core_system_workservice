// assemble.go —— agent 执行上下文装配器（#198 五维总账落地：2026-11-30 用户令「每一次
// agent 执行都用 RAG 做上下文缓存装配：ref docType 概念、ref 其他 session 记忆、global rule」）。
//
// 五维承载：
//
//	① ContextPack 装配：tagSig→Index.Find TopK，产物=文档锚 chips+why（可审计）；
//	② 缓存：packCache sync.Map，键=tagSig|docTypes|索引 version|记忆账尾——命中零重检；
//	③ docType 概念 ref：按 docType 名关键词检索概念/doctype 文档锚；
//	④ session 记忆召回：调用方传入记忆行（session_writeback 投影），拼入注入段；
//	⑤ 规则注入：规则文档锚（rule/ 族）随包装配——正文注入归执行通路（w6rule_inject 同源词形）。
//
// 诚实纪律：ix=nil 或零命中=Degraded 显式标注，不编造；缓存键含索引 version——索引推进即自然失效。
package contextidx

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// ChunkRef 装配包内文档锚行（kind/scope/name+score+why——run 视图据此展示「检索了什么」）。
// #208-B 三要素：注入词形升级为 id+title+brief——agent 拿到 id/title/brief 后可用
// context.find 只读工具调全文，不靠猜。
type ChunkRef struct {
	Kind  string  `json:"kind"`
	Scope string  `json:"scope,omitempty"`
	Name  string  `json:"name"`
	Title string  `json:"title,omitempty"`
	Brief string  `json:"brief,omitempty"`
	Score float64 `json:"score,omitempty"`
	Why   string  `json:"why,omitempty"`
}

// MemoryItem session 记忆召回行（session_writeback 投影同形——调用方从存储层取）。
type MemoryItem struct {
	At       string   `json:"at,omitempty"`
	Resource string   `json:"resource,omitempty"`
	Subject  string   `json:"subject,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Note     string   `json:"note,omitempty"`
}

// Pack 一次装配产物（payload 词形——spawn 桥直接塞 payload["contextPack"]）。
type Pack struct {
	CacheKey    string       `json:"cacheKey"`
	Tags        []string     `json:"tags,omitempty"`
	DocTypes    []string     `json:"docTypes,omitempty"`
	Chunks      []ChunkRef   `json:"chunks,omitempty"`
	Concepts    []ChunkRef   `json:"concepts,omitempty"`
	Rules       []ChunkRef   `json:"rules,omitempty"`
	Memories    []MemoryItem `json:"memories,omitempty"`
	Prompt      string       `json:"prompt"`
	Degraded    bool         `json:"degraded"`
	GeneratedAt time.Time    `json:"generatedAt"`
}

// packCache ② 装包缓存（并发安全；键含索引 version——索引推进键变即失效，旧项由容量上限清）。
var packCache sync.Map

const packCacheMax = 128

// DeriveTags 面判别词形（#193 前置：issue/上下文文本 → 面标签）。
// 规则=关键词命中即归面：ui（界面/前端/布局/样式/丑…）优先，其次 docs（文档/描述/规则），
// 缺省=engine。返回 tagSig 词形（裸 tag——find 查询词形兼容）。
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
func hitRefs(ix *Index, q FindQuery, k int) []ChunkRef {
	hits := ix.Find(q)
	if len(hits) > k {
		hits = hits[:k]
	}
	out := make([]ChunkRef, 0, len(hits))
	for _, h := range hits {
		out = append(out, ChunkRef{Kind: h.Doc.Kind, Scope: h.Doc.Scope, Name: h.Doc.Name,
			Title: anchorTitle(h.Doc), Brief: briefOf(h.Doc.Digest), Score: Round1(h.Score), Why: h.Why})
	}
	return out
}

// anchorTitle 锚行标题词形（空=回落 name；与 name 全等时省略——不重复占注入行宽）。
func anchorTitle(d Doc) string {
	if d.Title == "" || d.Title == d.Name {
		return ""
	}
	return d.Title
}

// briefOf 简要描述截断（60 rune 上限——注入行宽有界；末尾截断词形 …）。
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
			ln := strings.ToLower(r.Name)
			if strings.Contains(ln, strings.ToLower(dt)) || r.Score >= 20 {
				out = append(out, r)
				break
			}
		}
	}
	return out
}

// ruleRefs ⑤ 规则文档检索：q=rule 命中且名字含 rule 族词形。
func ruleRefs(ix *Index, k int) []ChunkRef {
	var out []ChunkRef
	for _, r := range hitRefs(ix, FindQuery{Q: "rule ux doc eng", K: k * 3}, k*3) {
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

// anchorWord 单锚注入词形（#208-B 三要素：id · title（score）——brief；全文用 context.find 调）。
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
	b.WriteString("【装配上下文·ContextPack（RAG 检索，缓存词形 cacheKey=")
	b.WriteString(p.CacheKey)
	b.WriteString("）·全文用 context.find 按查】\n")
	if p.Degraded {
		b.WriteString("（索引缺席或零命中——降级装配，不编造内容）\n")
	}
	if len(p.Chunks) > 0 {
		b.WriteString("【相关文档·id 标题 简述】\n")
		for _, c := range p.Chunks {
			b.WriteString("- ")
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
			if m.Note != "" {
				b.WriteString(" " + m.Note)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// Assemble 一次装配（①③⑤检索 + ④记忆拼装 + ②缓存）。
// ix=nil → Degraded 空包（不 panic 不编造）；memories 可 nil（无记忆账=降级词形）。
func Assemble(ix *Index, tags, docTypes []string, memories []MemoryItem, k int) *Pack {
	if k <= 0 {
		k = 8
	}
	sort.Strings(tags)
	sort.Strings(docTypes)
	memTail := ""
	if len(memories) > 0 {
		memTail = memories[len(memories)-1].At
	}
	ver := int64(0)
	if ix != nil {
		ver = ix.Version()
	}
	key := fmt.Sprintf("%s#%s#%d#%s", strings.Join(tags, "|"), strings.Join(docTypes, "|"), ver, memTail)
	if cached, ok := packCache.Load(key); ok {
		if p, ok := cached.(*Pack); ok {
			return p
		}
	}
	p := &Pack{CacheKey: key, Tags: tags, DocTypes: docTypes, Memories: memories, GeneratedAt: time.Now().UTC()}
	if ix == nil {
		// 索引缺席：记忆在账=有内容（半降级不冒充空）；全空=完整降级
		p.Degraded = len(memories) == 0
		p.Prompt = buildPrompt(p)
		cachePack(key, p)
		return p
	}
	p.Chunks = hitRefs(ix, FindQuery{Tags: tags, K: k}, k)
	p.Concepts = docTypeConcepts(ix, docTypes, 2)
	p.Rules = ruleRefs(ix, 5)
	p.Degraded = len(p.Chunks) == 0 && len(p.Concepts) == 0 && len(p.Rules) == 0 && len(p.Memories) == 0
	p.Prompt = buildPrompt(p)
	cachePack(key, p)
	return p
}

// cachePack 写缓存（容量上限：超限随机清一旧项——语义=软上限防膨胀，LRU 精度不必要）。
func cachePack(key string, p *Pack) {
	packCache.Store(key, p)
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

// splitKey "kind/scope/name" 词形拆解（缓存键拼装侧同源词形）。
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
