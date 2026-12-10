// ctx37_pack.go —— issue #37 第一段·背景装配器 v1（core_agent 独占新文件）。
//
// 设计权威：core_system/concepts/context.md §3 ContextPack/TagCtxShard、§4 生命周期；
// core_system/concepts/session.md §3 三路注入（基础命令 / service 描述 / global Index）
// + §6 第二段前缀稳定；R-CTX-4 三段式 Session。
//
// 本文件是**纯新增装配能力**，零改动既有 Go 文件：cmd/cored 既有的 apiserver /
// routes_sessions.go 契约面保持原样（G-14 的诚实降级词形不动），本装配器经独立
// ctx37 回环面（ctx37_serve.go）供 dsh 宿主插件读取并真注入会话。
//
// 诚实纪律：只有拿到真实 contextidx 索引才生成 degraded=false 的装配包；索引缺席
// 一律 503（不生成假包）。chunks 每条带 ref + hash（hash=rv 标记，非伪 commit sha），
// 逐块可溯源；baseCommands 直接复用 sessiontools 只读档目录（chat 会话零执行 ops）。
package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/promptrule"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessiontools"
)

const (
	ctx37APIVersion    = "context.core/v1"
	ctx37Kind          = "ContextPack"
	ctx37MaxTags       = 20
	ctx37MaxPerType    = 5
	ctx37ChunkK        = 12
	ctx37IndexK        = 12
	ctx37DefaultBudget = 30000
)

// ctx37Pack 第一段交付第二段的背景包（对外 JSON 词形对齐 context.md §3）。
type ctx37Pack struct {
	APIVersion     string         `json:"apiVersion"`
	Kind           string         `json:"kind"`
	SessionID      string         `json:"sessionId"`
	Revision       int64          `json:"revision"` // 每次装配单调推进（乐观锁/判别器）
	Degraded       bool           `json:"degraded"` // 真装配恒 false（索引缺席=不产包）
	DegradedReason string         `json:"degradedReason,omitempty"`
	Query          ctx37Query     `json:"query"`
	TagSig         []ctx37Tag     `json:"tagSig"`
	TagSigSource   string         `json:"tagSigSource"` // override|derived|none
	BaseCommands   []ctx37Command `json:"baseCommands"`
	Index          ctx37Index     `json:"index"`
	ShardsHit      []string       `json:"shardsHit"`
	DeltaSearched  []string       `json:"deltaSearched"`
	Shards         []ctx37Shard   `json:"shards"`
	Chunks         []ctx37Chunk   `json:"chunks"`
	Prefix         string         `json:"prefix"`         // 稳定段（同会话跨轮逐字复用，保 Prefix KV Cache）
	Delta          string         `json:"delta"`          // 增量段（仅本轮差量 Tag 侦察结果）
	PrefixRevision int64          `json:"prefixRevision"` // prefix 固定时的 revision（判别器）
	Tokens         int64          `json:"tokens"`
	TakeBudget     int64          `json:"takeBudget"`
	CacheKey       string         `json:"cacheKey"`
	Provenance     map[string]any `json:"provenance"`
	GeneratedAt    string         `json:"generatedAt"`
}

type ctx37Query struct {
	Text       string   `json:"text"`
	Tags       []string `json:"tags,omitempty"`
	TakeBudget int64    `json:"takeBudget"`
}

type ctx37Tag struct {
	TagType string  `json:"tagType"`
	Tag     string  `json:"tag"`
	TagKey  string  `json:"tagKey"`
	Weight  float64 `json:"weight"` // 0–100（统一标度）
}

type ctx37Command struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Desc string `json:"desc"`
}

type ctx37Index struct {
	Count   int             `json:"count"`
	Version int64           `json:"version"`
	Docs    []ctx37IndexDoc `json:"docs"`
}

type ctx37IndexDoc struct {
	Key   string  `json:"key"`
	Kind  string  `json:"kind"`
	Scope string  `json:"scope"`
	Name  string  `json:"name"`
	Score float64 `json:"score"`
	Why   string  `json:"why"`
}

type ctx37Shard struct {
	TagKey  string   `json:"tagKey"`
	Docs    int      `json:"docs"`
	TopDocs []string `json:"topDocs"`
	Stale   bool     `json:"stale"`
	Version int64    `json:"version"`
	BuiltAt string   `json:"builtAt"`
}

type ctx37Chunk struct {
	Kind   string  `json:"kind"`
	Scope  string  `json:"scope"`
	Name   string  `json:"name"`
	Ref    string  `json:"ref"`
	Hash   string  `json:"hash"`
	Why    string  `json:"why"`
	Score  float64 `json:"score"`
	Tokens int64   `json:"tokens"`
}

// ctx37SessionState 会话内装配态（prefix 稳定复用 + revision 单调 + 差量 Tag 判定）。
type ctx37SessionState struct {
	mu             sync.Mutex
	revision       int64
	prefix         string
	prefixRevision int64
	seenTags       map[string]bool
	lastKey        string     // 同参重复读幂等（GET 不推 revision）
	lastPack       *ctx37Pack // 同参复用上一装配包（稳定 prefix/revision）
}

var ctx37States = struct {
	sync.Mutex
	m map[string]*ctx37SessionState
}{m: map[string]*ctx37SessionState{}}

func ctx37StateOf(sessionID string, reset bool) *ctx37SessionState {
	ctx37States.Lock()
	defer ctx37States.Unlock()
	if reset {
		delete(ctx37States.m, sessionID)
	}
	st := ctx37States.m[sessionID]
	if st == nil {
		st = &ctx37SessionState{seenTags: map[string]bool{}}
		ctx37States.m[sessionID] = st
	}
	return st
}

// ctx37Assemble 生成真实 ContextPack。ix=nil/空 session=显式错误（不产假包）。
func ctx37Assemble(ix *contextidx.Index, sessionID, query string, tags []string, budget int) (*ctx37Pack, error) {
	if ix == nil {
		return nil, fmt.Errorf("contextidx 索引未装配")
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, fmt.Errorf("sessionId 必填")
	}
	if budget <= 0 {
		budget = ctx37DefaultBudget
	}
	st := ctx37StateOf(sessionID, false)
	st.mu.Lock()
	defer st.mu.Unlock()
	tagSig, source := ctx37ResolveTags(ix, query, tags)
	tagKeys := make([]string, 0, len(tagSig))
	for _, t := range tagSig {
		tagKeys = append(tagKeys, t.TagKey)
	}
	sort.Strings(tagKeys)
	// 同参重复读幂等：GET 不推 revision（revision 只在输入/索引版本真变时前进）。
	assemblyKey := query + "\x00" + strings.Join(tagKeys, ",") + "\x00" + strconv.Itoa(budget) + "\x00" + strconv.FormatInt(ix.Version(), 10)
	if st.lastKey == assemblyKey && st.lastPack != nil {
		return st.lastPack, nil
	}
	st.revision++

	// 三路注入之一：基础命令（只读档单一真相源，chat 档零执行 ops）。
	base := make([]ctx37Command, 0)
	for _, t := range sessiontools.VisibleTools(sessiontools.ProfileChat) {
		base = append(base, ctx37Command{Name: t.Name, Kind: string(t.Kind), Desc: t.Desc})
	}

	// 三路注入之三：global Index（按 tagSig/q 的 TopK 投影——不灌全文）。
	hits := ix.Find(contextidx.FindQuery{Q: query, Tags: tagKeys, K: ctx37IndexK})
	indexDocs := make([]ctx37IndexDoc, 0, len(hits))
	for _, h := range hits {
		indexDocs = append(indexDocs, ctx37IndexDoc{
			Key: h.Doc.Key(), Kind: h.Doc.Kind, Scope: h.Doc.Scope, Name: h.Doc.Name,
			Score: h.Score, Why: h.Why,
		})
	}

	// TagCtxShard：命中（已见且未 stale）直接切片；新/失效 Tag 才差量重建。
	shardCache := ix.Shards()
	shardsHit, deltaSearched, shards := []string{}, []string{}, []ctx37Shard{}
	for _, key := range tagKeys {
		typ, tag, found := strings.Cut(key, ":")
		if !found {
			typ, tag = "", key
		}
		peek, known := shardCache.Peek(typ, tag)
		if !known || peek.Stale {
			deltaSearched = append(deltaSearched, key)
		} else {
			shardsHit = append(shardsHit, key)
		}
		sh := shardCache.Get(typ, tag) // 缺席/stale=访问时重建（差量只在需要的 Tag 上发生）
		top := sh.DocKeys
		if len(top) > 8 {
			top = top[:8]
		}
		shards = append(shards, ctx37Shard{
			TagKey: sh.TagKey, Docs: len(sh.DocKeys), TopDocs: append([]string{}, top...),
			Stale: sh.Stale, Version: sh.Version, BuiltAt: sh.BuiltAt.UTC().Format(time.RFC3339Nano),
		})
	}

	// chunks：差量侦察结果 + 索引命中。
	chunkHits := ix.Find(contextidx.FindQuery{Q: query, Tags: tagKeys, K: ctx37ChunkK})
	chunks := make([]ctx37Chunk, 0, len(chunkHits))
	for _, h := range chunkHits {
		d := h.Doc
		chunks = append(chunks, ctx37Chunk{
			Kind: d.Kind, Scope: d.Scope, Name: d.Name,
			Ref: d.Key() + "#index", Hash: "rv:" + strconv.FormatInt(d.RV, 10),
			Why: h.Why, Score: h.Score, Tokens: ctx37TokenEstimate(d.Digest),
		})
	}

	// prefix 稳定段：同会话只构建一次，后续逐字复用（Prefix KV Cache 不推翻重建）。
	if st.prefix == "" {
		st.prefix = ctx37BuildPrefix(base, tagKeys, indexDocs)
		st.prefixRevision = st.revision
	}
	// delta 增量段：只带本轮新命中的 Tag 与 chunk（跨轮不再重复已装配的背景）。
	newTags := []string{}
	for _, k := range tagKeys {
		if !st.seenTags[k] {
			newTags = append(newTags, k)
			st.seenTags[k] = true
		}
	}
	delta := ctx37BuildDelta(newTags, chunks, st.revision)
	tokens := ctx37TokenEstimate(st.prefix) + ctx37TokenEstimate(delta)
	for _, c := range chunks {
		tokens += c.Tokens
	}
	// takeBudget 硬约束：超预算从尾部裁剪 chunk（保高相关在前）。
	for tokens > int64(budget) && len(chunks) > 0 {
		tokens -= chunks[len(chunks)-1].Tokens
		chunks = chunks[:len(chunks)-1]
	}

	pack := &ctx37Pack{
		APIVersion: ctx37APIVersion, Kind: ctx37Kind, SessionID: sessionID,
		Revision: st.revision, Degraded: false,
		Query:  ctx37Query{Text: query, Tags: tagKeys, TakeBudget: int64(budget)},
		TagSig: tagSig, TagSigSource: source,
		BaseCommands: base,
		Index:        ctx37Index{Count: ix.Len(), Version: ix.Version(), Docs: indexDocs},
		ShardsHit:    shardsHit, DeltaSearched: deltaSearched, Shards: shards, Chunks: chunks,
		Prefix: st.prefix, Delta: delta, PrefixRevision: st.prefixRevision,
		Tokens: tokens, TakeBudget: int64(budget),
		CacheKey: "pack:" + strings.Join(tagKeys, ",") + ":" + strconv.FormatInt(ix.Version(), 10),
		Provenance: map[string]any{
			"assembler": "ctx37:v1", "source": "contextidx+sessiontools",
			"tagShardHitRate": ctx37HitRate(len(shardsHit), len(tagKeys)),
			"prefixStable":    st.prefixRevision == 1 || st.prefixRevision < st.revision,
		},
		GeneratedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	st.lastKey, st.lastPack = assemblyKey, pack
	return pack, nil
}

// ctx37ResolveTags 显式 tagSig 优先（≤20/每 tagType≤5）；缺席则从 query 命中文档 tag 派生。
func ctx37ResolveTags(ix *contextidx.Index, query string, tags []string) ([]ctx37Tag, string) {
	perType := map[string]int{}
	seen := map[string]bool{}
	out := []ctx37Tag{}
	add := func(key string, weight float64) bool {
		key = strings.TrimSpace(key)
		if key == "" || seen[key] || len(out) >= ctx37MaxTags {
			return false
		}
		typ, tag, found := strings.Cut(key, ":")
		if !found {
			typ, tag = "", key
		}
		if tag == "" || perType[typ] >= ctx37MaxPerType {
			return false
		}
		seen[key] = true
		perType[typ]++
		out = append(out, ctx37Tag{TagType: typ, Tag: tag, TagKey: key, Weight: weight})
		return true
	}
	for _, raw := range tags {
		add(raw, 100)
	}
	if len(out) > 0 {
		return out, "override"
	}
	// 派生：用 query 走同一索引 TopK；按 tag 命中次数排序（0–100 统一标度=命中最高分）。
	scores := map[string]float64{}
	for _, h := range ix.Find(contextidx.FindQuery{Q: query, K: ctx37ChunkK}) {
		for _, t := range h.Doc.Tags {
			key := t.Key()
			if h.Score > scores[key] {
				scores[key] = h.Score
			}
		}
	}
	keys := make([]string, 0, len(scores))
	for k := range scores {
		keys = append(keys, k)
	}
	sort.SliceStable(keys, func(i, j int) bool {
		if scores[keys[i]] != scores[keys[j]] {
			return scores[keys[i]] > scores[keys[j]]
		}
		return keys[i] < keys[j]
	})
	for _, k := range keys {
		add(k, scores[k])
	}
	if len(out) > 0 {
		return out, "derived"
	}
	return out, "none"
}

// ctx37BuildPrefix 规范定序的稳定背景头（基础命令 + global Index 顶层 + tagSig）。
func ctx37BuildPrefix(base []ctx37Command, tagKeys []string, docs []ctx37IndexDoc) string {
	var b strings.Builder
	b.WriteString("【背景·基础命令（只读，chat 会话零执行）】\n")
	for _, c := range base {
		b.WriteString("- " + c.Name + "：" + c.Desc + "\n")
	}
	// 行为规则随会话 prefix 下发（单一真相源=promptrule）：回答先过 ref 冲突判定；
	// bug 处置文档先行（R-DOC-12）——chat 各模式处理 bug 报告同一顺序（#448）。
	b.WriteString(promptrule.AnswerRefConflictRule())
	b.WriteString(promptrule.BugFirstDocRule())
	b.WriteString("【背景·global Index 顶层】\n")
	for _, d := range docs {
		b.WriteString("- " + d.Key + "（score=" + strconv.FormatFloat(d.Score, 'f', 1, 64) + "）\n")
	}
	b.WriteString("【背景·tagSig】\n- " + strings.Join(tagKeys, ", ") + "\n")
	return b.String()
}

// ctx37BuildDelta 增量背景段（仅新命中 Tag 与其 chunk 摘要；无新增=显式空态）。
func ctx37BuildDelta(newTags []string, chunks []ctx37Chunk, revision int64) string {
	if len(newTags) == 0 {
		return "（本轮无新增差量 Tag；沿用会话已装配 prefix）"
	}
	var b strings.Builder
	b.WriteString("【背景增量 rev=" + strconv.FormatInt(revision, 10) + "｜新命中 Tag=" + strings.Join(newTags, ", ") + "】\n")
	for _, c := range chunks {
		b.WriteString("- [" + c.Hash + "] " + c.Ref + "：" + c.Why + "\n")
	}
	return b.String()
}

func ctx37TokenEstimate(text string) int64 {
	n := len([]rune(text))
	if n == 0 {
		return 0
	}
	return int64(n/2 + 1) // 粗略估计（汉字≈2 token/字，英文≈4 字符/token 折中）
}

func ctx37HitRate(hit, total int) float64 {
	if total == 0 {
		return 100
	}
	return float64(int(10000*hit/total)) / 100
}
