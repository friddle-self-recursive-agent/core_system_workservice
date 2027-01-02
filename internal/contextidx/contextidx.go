// Package contextidx 上下文索引数据面（P0）：读侧派生内存 DocIndex + 全局相关性 +
// 按 Tag 分片缓存（TagCtxShard）+ trace 1:N 双向聚合（BUG-002/005/011）。
//
// 设计依据：core_design/concepts/context.md（0–100 全局相关性、按 Tag 分片、
// rebuildThreshold 缺省 75 只对高相关条目失效重建）、rule/rule_doc.md R-DOC-9
// （frontmatter metadata.trace 双向 1:N 追踪）、acceptance/bugs/bug.md B2/B5/B11。
//
// 红线：纯读侧派生——零 DocType、零入库、零写路径（索引与分片缓存删掉可重建，
// 权威=repository 对象面）；索引构建 O(N) 一次 + 单对象 chunk 增量（BUG-005：
// SystemChannel 只重切更新对象自身的索引块，其余条目零重算）；find 只用索引字段
// （tags/keywords/scope），不全库扫正文。
package contextidx

import (
	"context"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// ───────────────────────── 索引条目模型 ─────────────────────────

// Tag 打标对（frontmatter tags：[{tag, tag_type}]——R-DOC-6 侧车同形态）。
type Tag struct {
	Tag     string `json:"tag"`
	TagType string `json:"tag_type"`
}

// Key 对象键形态 kind/scope/name（involvedRef 惯例）。
func (t Tag) Key() string {
	if t.TagType == "" {
		return t.Tag
	}
	return t.TagType + ":" + t.Tag
}

// TraceRef trace 声明引用（R-DOC-9：trace.implements/verifies 数组项）。
type TraceRef struct {
	TargetRev string   `yaml:"targetRev,omitempty" json:"targetRev,omitempty"`
	Doc       string   `yaml:"doc" json:"doc"`                                 // 设计/实现文档 URI 或 kind/scope/name
	Sections  []string `yaml:"sections,omitempty" json:"sections,omitempty"`   // 章节/条款锚点
	Rev       string   `yaml:"designRev,omitempty" json:"designRev,omitempty"` // 对齐时的上游 rv/sha（verifies 侧=targetRev 同槽）
}

// Trace frontmatter metadata.trace 段（R-DOC-9 双端结构；缺席=零值=无 trace 声明）。
type Trace struct {
	Implements []TraceRef `yaml:"implements,omitempty" json:"implements,omitempty"`
	Verifies   []TraceRef `yaml:"verifies,omitempty" json:"verifies,omitempty"`
	Requires   []string   `yaml:"requires,omitempty" json:"requires,omitempty"` // 声明必须具备下游覆盖的 ImplDoc/VerifyDoc
}

// Doc 索引条目（对象 frontmatter 的投影——只用索引字段，正文不进索引）。
type Doc struct {
	DesignOwner
	sourceHash     string   // hash of the exact input bytes, never of a derived summary
	Kind           string   `json:"kind"`
	Scope          string   `json:"scope"`
	Name           string   `json:"name"`
	RV             int64    `json:"resourceVersion,omitempty"`
	Title          string   `json:"title,omitempty"`
	Importance     int      `json:"importance,omitempty"` // 合成后的全局重要度（humanScore/Δ_emp 派生）
	baseImportance int      `json:"-"`                    // 声明分（合成前基准——经验项重投影用，不写回正文）
	Level          string   `json:"-"`                    // L0..L4 层级声明（L0 宪法保底 95）
	HumanScore     *int     `json:"-"`                    // ？0–100 界面人工评分；nil=未评分
	ReferenceOnly  bool     `json:"referenceOnly,omitempty"`
	DocScope       string   `json:"docScope,omitempty"`
	Environments   []string `json:"environments,omitempty"`
	Tags           []Tag    `json:"tags,omitempty"`
	Keywords       []string `json:"-"` // 标题/摘要关键词（切好的索引字段；S_kw 用，不外投）
	Digest         string   `json:"digest,omitempty"`
	// Related 显式对象键引用（[Kind]/scope/name、trace 上下游等）——find 结果/投影携带。
	Related []string `json:"related,omitempty"`
	// Owner/AccessScope 会话条目的可见性来源（仅内存索引使用，不随投影外投）。
	Owner       string `json:"-"`
	AccessScope string `json:"-"`
	Trace       Trace  `json:"-"`
	// bundle 上游链（R-TYPE-4 / scheme v2.1 P1）：仅 kind=Scheme 条目携带——五指针 role→
	// 声明原文（core://|self:// 形态，判定归 scheme.DocChain）+ spec.kinds[].kind 名清单
	// （DocChain(kind) 定位声明该 kind 的 bundle）。缺席=零值=链未声明（≠断裂）。
	ChainRefs   map[string]string `json:"-"`
	BundleKinds []string          `json:"-"`
	Embedding   []float32         `json:"-"` // #177 语义嵌入（读侧派生——缺席=四因子诚实降级）
	AppliedAt   time.Time         `json:"-"` // 最近一次增量落索引时刻（观测用）
}

// Key 对象键 kind/scope/name。
func (d *Doc) Key() string { return d.Kind + "/" + d.Scope + "/" + d.Name }

// ───────────────────────── 索引 ─────────────────────────

// ObjectSource 文档对象读取源（apiserver.ObjectSource 同形——本包自定义最小口面，
// 不反向依赖 apiserver；repository.GitRepo / SQLiteRepo 均满足）。
type ObjectSource interface {
	Get(ctx context.Context, kind, scope, name string) (*repository.Object, error)
	List(ctx context.Context, kind, scope string) ([]*repository.Object, error)
}

// Index 内存 DocIndex（并发安全；读=快照投影，写=单对象 chunk 增量）。
var nextIndexID atomic.Uint64

type Index struct {
	designChange atomic.Pointer[func(string, []byte)]
	cacheID      uint64
	mu           sync.RWMutex
	docs         map[string]*Doc // key=kind/scope/name
	declSink     DeclareSink     // #189 空态可派生锚投影面（装配层注入；nil=零投影）
	src          ObjectSource
	kinds        func() []string // kind 枚举（scheme.ListKinds 适配；nil=单 kind 注入测试）
	shards       *ShardCache
	evo          *EvolutionState // 打分演化派生面
	version      atomic.Int64    // 索引版本（每次增量推进——分片缓存键形态 cacheKey 用）

	// #177 向量语义检索：Embedder 装配面 + 内存向量索引（embMu 独立锁——与 docs 写分离）。
	embMu    sync.RWMutex
	embedder Embedder
	vectors  *VectorIndex

	// #200 索引扩源：设计文档读源（docrepo.Set 经装配层适配注入）。独立锁——Start 例程
	// 先于 --design-repo 装配启动，绑定与事件跟随零数据竞争；与 ix.mu（docs 写）分离。
	designMu  sync.RWMutex
	designSrc DesignSource

	// bundle 上游链形态映射根（R-TYPE-4：core://=core_system 仓根、self://=docsRoot；
	// 装配层 SetChainRoots 注入。零值=该形态判不了——诚实降级，不误报断裂）。
	chainRoots scheme.ChainRoots
}

// New 构建空索引。src=对象读取源；kinds=注册 kind 枚举（可为 nil——增量路径仍可用）。
// 分片失效阈值经 ThresholdFromEnv 接线（G-07/R-CTX-5：CORE_SYSTEM_CTX_REBUILD_THRESHOLD
// env 可调，缺省 75——生产装配 contextidx.New 单点生效，不再硬编码）。
func New(src ObjectSource, kinds func() []string) *Index {
	ix := &Index{cacheID: nextIndexID.Add(1), docs: map[string]*Doc{}, src: src, kinds: kinds}
	ix.shards = newShardCache(ix, ThresholdFromEnv())
	return ix
}

// Shards 分片缓存面（TagCtxShard——访问时 stale 重建）。
func (ix *Index) Shards() *ShardCache { return ix.shards }

// ───────────────── 打分演化接线（BUG-006/R-CTX-7）─────────────────

// SetEvolution 挂载/摘除演化派生面（nil=摘除——确定性回到「无经验项」口径）。
// 挂载即对在册 chunk 全量重投影一次（Δ_emp 立即生效），之后走 ApplyAttribution 增量。
func (ix *Index) SetEvolution(e *EvolutionState) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.evo = e
	if e == nil {
		return
	}
	for _, d := range ix.docs {
		ix.resynthesizeLocked(d, e)
	}
	ix.version.Add(1)
}

// Evolution 当前演化面。
func (ix *Index) Evolution() *EvolutionState {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return ix.evo
}

// resynthesizeLocked 用当前 Δ_emp 重算单 chunk 的 Importance（基准/人工/经验项同源，
// L0 floor 由 SynthesizeImportanceWithEmpirical 保证；d 为索引内指针——持 ix.mu 调）。
func (ix *Index) resynthesizeLocked(d *Doc, evo *EvolutionState) {
	if d == nil || evo == nil {
		return
	}
	d.Importance = SynthesizeImportanceWithEmpirical(d.baseImportance, d.Level, d.HumanScore, evo.Delta(d.Key()))
}

// ApplyAttribution 第三段归因落演化面 + 受影响 chunk 增量重投影（O(受影响文档数)，
// 零全量重建——BUG-005 增量纪律）。演化面未挂载时只做结构化投影。
func (ix *Index) ApplyAttribution(in []Attribution) AttributionReport {
	ix.mu.RLock()
	evo := ix.evo
	ix.mu.RUnlock()
	if evo == nil {
		return ProjectAttributions(in)
	}
	rep := evo.Apply(in)
	changed := evo.ChangedKeys()
	ix.mu.Lock()
	n := 0
	for _, key := range changed {
		if d, ok := ix.docs[key]; ok {
			ix.resynthesizeLocked(d, evo)
			n++
		}
	}
	if n > 0 {
		ix.version.Add(1)
	}
	ix.mu.Unlock()
	return rep
}

// LastAttribution 最近一批归因结构化投影（未挂载=空报告）。
func (ix *Index) LastAttribution() AttributionReport {
	evo := ix.Evolution()
	if evo == nil {
		return AttributionReport{}
	}
	return evo.LastReport()
}

// EmpiricalDelta 单文档经验项读数（审计/控制台观测面；未挂载=0）。
func (ix *Index) EmpiricalDelta(docKey string) float64 {
	return ix.Evolution().Delta(docKey)
}

// LocalTagRelevance 局部 tagRelevance 读数（局部/全局解耦的观测面；未挂载=0）。
func (ix *Index) LocalTagRelevance(docKey, tagKey string) float64 {
	return ix.Evolution().LocalTagRelevance(docKey, tagKey)
}

// Version 索引版本（增量计数——投影观察增量是否发生）。
func (ix *Index) Version() int64 { return ix.version.Load() }

// SetEmbedder 装配嵌入能力（幂等覆盖；nil=摘除——诚实降级四因子）。缺席时不建向量索引。
func (ix *Index) SetEmbedder(e Embedder) {
	ix.embMu.Lock()
	defer ix.embMu.Unlock()
	ix.embedder = e
	if e != nil && ix.vectors == nil {
		ix.vectors = NewVectorIndex()
	}
}

// SetVectors 挂向量索引（装配层 sqlite 回载后注入——重启零重复嵌入）。
func (ix *Index) SetVectors(v *VectorIndex) {
	ix.embMu.Lock()
	defer ix.embMu.Unlock()
	ix.vectors = v
}

// EmbedAll 全量嵌入（Build 后装配路径；逐文档 title+digest 形态——嵌入失败=显式报错
// 返回，已入册向量保留（诚实部分降级，不整册回滚）。Embedder 缺席=nil 零操作。
func (ix *Index) EmbedAll(ctx context.Context) error {
	ix.embMu.RLock()
	emb, vec := ix.embedder, ix.vectors
	ix.embMu.RUnlock()
	if emb == nil {
		return nil
	}
	ix.mu.RLock()
	docs := make([]*Doc, 0, len(ix.docs))
	for _, d := range ix.docs {
		docs = append(docs, d)
	}
	ix.mu.RUnlock()
	texts := make([]string, 0, len(docs))
	keys := make([]string, 0, len(docs))
	for _, d := range docs {
		texts = append(texts, d.Title+" "+d.Digest)
		keys = append(keys, d.Key())
	}
	vecs, err := emb.Embed(ctx, texts)
	if err != nil {
		return err
	}
	for i, key := range keys {
		if i < len(vecs) {
			vec.Set(key, vecs[i])
			docs[i].Embedding = vecs[i] // 索引字段同源（Relevance S_sem 读此）
		}
	}
	return nil
}

// Build 全量构建（启动一次 O(N)：逐注册 kind 跨 scope 枚举 → 逐对象切 chunk）。
// 单对象解析失败跳过不阻断（坏对象在写路径已被 ErrContent 拦，此处防御读面）。
func (ix *Index) Build(ctx context.Context) error {
	if ix.src == nil {
		return nil
	}
	kinds := []string{}
	if ix.kinds != nil {
		kinds = ix.kinds()
	}
	built := map[string]*Doc{}
	ix.mu.RLock()
	evo := ix.evo
	ix.mu.RUnlock()
	for _, kind := range kinds {
		objs, err := ix.src.List(ctx, kind, "")
		if err != nil {
			continue // 单 kind 枚举失败不阻断全量（读面降级，kind 下次增量自愈）
		}
		for _, o := range objs {
			if d := ParseDoc(o); d != nil {
				ix.resynthesizeLocked(d, evo) // Δ_emp 派生（无演化面=同值）
				built[d.Key()] = d
			}
		}
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.docs = built
	ix.version.Add(1)
	return nil
}

// UpdateObject 单对象 chunk 增量（BUG-005 核心落点：SystemChannel 只重切更新对象自身的
// 索引块——其余条目零重算、零全量重建）。对象已删（content 不可解析或 Get 缺席）=摘除
// 自身 chunk，并对受影响分片标 stale（G-18 删除面失效——高相关分片下次访问重建）。
// 返回是否落索引。
func (ix *Index) UpdateObject(o *repository.Object) bool {
	if o == nil || o.Kind == "" {
		return false
	}
	d := ParseDoc(o) // 已删/不可解析=nil → 摘除路径
	key := (&Doc{Kind: o.Kind, Scope: o.Scope, Name: o.Name}).Key()
	ix.mu.RLock()
	evo := ix.evo
	ix.mu.RUnlock()
	ix.mu.Lock()
	previous := ix.docs[key]
	var removed *Doc
	if d == nil {
		old, ok := ix.docs[key]
		if !ok {
			ix.mu.Unlock()
			return false
		}
		removed = old // 摘除前留档：分片失效按删除前形态打分（G-18）
		delete(ix.docs, key)
	} else {
		ix.resynthesizeLocked(d, evo) // Δ_emp 重投影（无演化面=同值）
		ix.docs[d.Key()] = d
	}
	ix.version.Add(1)
	ix.mu.Unlock()
	if removed != nil {
		ix.shards.invalidate(removed, "DocRemoved")
	} else {
		ix.shards.Invalidate(d)
	}
	ix.shards.invalidateTagChanges(previous, d)
	return true
}

// PutDoc 直接插入一条索引条目（docwatch 观察面对账锚——d nil=摘除；分片失效同口径不旁路）。
// 与 UpdateObject 同锁路径：条目键=d.Key()，演化重投影/版本号/删除面分片失效同款。
func (ix *Index) PutDoc(d *Doc) bool {
	if ix == nil {
		return false
	}
	if d == nil || d.Kind == "" {
		return false
	}
	ix.mu.RLock()
	evo := ix.evo
	ix.mu.RUnlock()
	ix.mu.Lock()
	ix.resynthesizeLocked(d, evo)
	ix.docs[d.Key()] = d
	ix.version.Add(1)
	ix.mu.Unlock()
	ix.shards.invalidate(d, schemelib.EventTypeSystemChannel)
	return true
}

// Remove 文档删除失效面（G-18/R-CTX-5 删除即失效）：摘除索引 chunk ∧ 对受影响分片标
// stale——删后 find 立即不命中（Find 读 chunk 集，无需等 rebuild）。仓库侧文档删除路径
// 装配钩子的唯一落点（同步调用一次即可；事件跟随路 Start 的 Get 失败形态同走本实现）。
// 返回是否确有删除（键不在册=false 幂等）。
func (ix *Index) Remove(kind, scope, name string) bool {
	return ix.UpdateObject(&repository.Object{Kind: kind, Scope: scope, Name: name})
}

// Get 按键取条目（快照；返回副本防外改）。
func (ix *Index) Get(kind, scope, name string) (*Doc, bool) {
	key := (&Doc{Kind: kind, Scope: scope, Name: name}).Key()
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	d, ok := ix.docs[key]
	if !ok {
		return nil, false
	}
	cp := *d
	return &cp, true
}

// GetByKey involved 锚形态（Kind/scope/name 三段）→ 索引条目快照（docwatch 观察面消费；
// DesignDoc/<repo>/<path> 多段形态=不支持——索引条目键恒三段）。缺席=false。
func (ix *Index) GetByKey(involved string) (*Doc, bool) {
	segs := strings.Split(involved, "/")
	if len(segs) < 3 {
		return nil, false
	}
	return ix.Get(segs[0], strings.Join(segs[1:len(segs)-1], "/"), segs[len(segs)-1])
}

// CodeDocs 代码索引条目快照（scope=code/<repo> 形态——docwatch 文档↔代码影响面打分源；
// 零代码条目=空切片诚实缺席）。
func (ix *Index) CodeDocs() []*Doc {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	out := make([]*Doc, 0, len(ix.docs))
	for _, d := range ix.docs {
		if strings.HasPrefix(d.Scope, "code/") {
			cp := *d
			out = append(out, &cp)
		}
	}
	return out
}

// Len 索引条目数。
func (ix *Index) Len() int {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return len(ix.docs)
}

// Start SystemChannel 订阅热路径（flowbind.Materializer 同款范式——事件→单对象 Get→
// chunk 增量，零全量枚举）。阻塞调用，装配层 go 例程承载。
func (ix *Index) Start(ctx context.Context, bus *eventbus.Bus) {
	ix.start(ctx, bus, true)
}

// StartDesignUpdates follows persisted design documents when database object commits
// already update the index synchronously.
func (ix *Index) StartDesignUpdates(ctx context.Context, bus *eventbus.Bus) {
	ix.start(ctx, bus, false)
}

func (ix *Index) start(ctx context.Context, bus *eventbus.Bus, includeObjects bool) {
	if ix == nil || bus == nil {
		return
	}
	ch, cancel := bus.Subscribe(schemelib.EventTypeSystemChannel)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-ch:
			// #200 索引扩源：DesignDoc/<repo>/<path> 事件走设计文档增量路（path 含多级 /，
			// 不能用 splitInvolved 尾段当 name）——读源缺席/删除=摘除 chunk。
			if repo, path, isDesign := splitDesignInvolved(ev.Involved); isDesign {
				path = strings.TrimSuffix(path, ".metadatainfo")
				ix.refreshDesignDoc(ix.designSource(), repo, path)
				continue
			}
			if !includeObjects || ix.src == nil {
				continue
			}
			kind, scope, name, ok := splitInvolved(ev.Involved)
			if !ok {
				continue
			}
			// 单对象读回 + 自身 chunk 重切（读失败=对象已删——删除形态与坏对象同路：
			// 摘除 chunk + 分片失效，G-18 删后 find 立即不命中）。
			o, err := ix.src.Get(ctx, kind, scope, name)
			if err != nil {
				ix.Remove(kind, scope, name)
				continue
			}
			ix.UpdateObject(o)
		}
	}
}

// splitInvolved 三段拆解（kind/scope/name——scope 允许多段，尾段=name）。
func splitInvolved(involved string) (kind, scope, name string, ok bool) {
	parts := strings.Split(involved, "/")
	if len(parts) < 3 || parts[0] == "" || parts[len(parts)-1] == "" {
		return "", "", "", false
	}
	kind = parts[0]
	name = parts[len(parts)-1]
	scope = strings.Join(parts[1:len(parts)-1], "/")
	if scope == "" {
		return "", "", "", false
	}
	return kind, scope, name, true
}

// ───────────────────────── find / 投影 ─────────────────────────

// FindQuery find 输入（query-doc 虚构输入：q=关键词形态、tags=tagType:tag 或 tag）。
type FindQuery struct {
	Favored             map[string]bool `json:"-"`
	Allowed             map[string]bool `json:"-"` // nil = unrestricted, empty = no documents
	Visible             func(Doc) bool  `json:"-"` // optional per-entry visibility filter (scoped docs/sessions)
	Q                   string
	Tags                []string
	K                   int
	RequireContentMatch bool
	PreferSystemMatch   bool `json:"-"` // prioritize explicit system identifiers before top-k
	ExcludeKind         string
}

// Hit find 单命中行。
type Hit struct {
	Doc       Doc
	Score     float64   `json:"score"`     // 0–100（一位小数）
	Relevance Breakdown `json:"relevance"` // 四因子分项
	Why       string    `json:"why"`       // 确定性归因（tag/关键词/scope 命中形态）
}

// Find TopK 检索：query-doc（q/tags 虚构）× 全索引 Relevance 排序（只用索引字段，
// O(N) 次纯函数打分零正文扫描）。k≤0=缺省 10，>50 收敛 50（防拖库同口径）。
func (ix *Index) Find(q FindQuery) []Hit {
	if q.K <= 0 {
		q.K = 10
	}
	if q.K > 50 {
		q.K = 50
	}
	qd := &Doc{Title: q.Q, Tags: parseTagList(q.Tags), Keywords: Tokenize(q.Q + " " + strings.Join(q.Tags, " "))}
	topic := &Doc{Keywords: Tokenize(q.Q)}
	var identifiers []string
	if q.RequireContentMatch {
		for _, word := range topic.Keywords {
			if len(word) >= 3 && word[0] >= 'a' && word[0] <= 'z' {
				identifiers = append(identifiers, word)
			}
		}
	}
	// #177 语义因子：查询嵌入（Embedder 缺席=诚实降级——S_sem 零贡献四因子原样）。
	ix.embMu.RLock()
	emb, vec := ix.embedder, ix.vectors
	ix.embMu.RUnlock()
	if emb != nil && vec != nil {
		if qvecs, err := emb.Embed(context.Background(), []string{q.Q}); err == nil && len(qvecs) == 1 {
			qd.Embedding = qvecs[0]
		}
	}
	ix.mu.RLock()
	all := make([]*Doc, 0, len(ix.docs))
	for key, d := range ix.docs {
		if q.Allowed != nil && !q.Allowed[key] {
			continue
		}
		if q.Visible != nil && !q.Visible(*d) {
			continue
		}
		copy := *d
		all = append(all, &copy)
	}
	ix.mu.RUnlock()

	// Tokenize splits punctuation, so names sharing a prefix (e.g. shop-ui
	// and shop-api) become indistinguishable when a suffix is short.
	var names []string
	if q.PreferSystemMatch {
		names = strings.FieldsFunc(strings.ToLower(q.Q), func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.')
		})
	}
	priority := map[string]int{}
	hits := make([]Hit, 0, len(all))
	for _, d := range all {
		if q.ExcludeKind != "" && d.Kind == q.ExcludeKind {
			continue
		}
		// #177 语义注入：索引文档嵌入查表（缺席=nil——Relevance 内零贡献诚实降级）。
		if vec != nil && len(d.Embedding) == 0 {
			d.Embedding = vec.Get(d.Key())
		}
		score, bd := Relevance(qd, d)
		rank := explicitOwner(*d, names)
		if rank == 0 && (score <= 0 || q.RequireContentMatch && !hasTopicMatch(topic, d, bd, identifiers)) {
			continue // 零相关不入榜（context.md ② RankScore θ_min 同旨——毫不相关不混入）
		}
		why := whyOf(qd, d, bd)
		if rank > 0 {
			priority[d.Key()] = rank
			why = "系统标识精确匹配 " + why
		}
		if q.Favored[d.Key()] {
			score += 5
			if score > 100 {
				score = 100
			}
			why += " + verified reference"
		}
		hits = append(hits, Hit{Doc: *d, Score: Round1(score), Relevance: bd, Why: why})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if len(priority) != 0 {
			if a, b := priority[hits[i].Doc.Key()], priority[hits[j].Doc.Key()]; a != b {
				return a > b
			}
		}
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		if q.PreferSystemMatch {
			left, right := systemMatch(hits[i].Doc, topic.Keywords), systemMatch(hits[j].Doc, topic.Keywords)
			if left != right {
				return left > right
			}
		}
		return hits[i].Doc.Key() < hits[j].Doc.Key() // 同分按键字典序（确定性投影）
	})
	if len(hits) > q.K {
		hits = hits[:q.K]
	}
	return hits
}

func explicitOwner(d Doc, names []string) int {
	if len(names) == 0 {
		return 0
	}
	if d.Kind == schemelib.KindServiceDesc && slices.Contains(names, strings.ToLower(d.Name)) {
		return 3
	}
	if d.System == "" || !slices.Contains(names, strings.ToLower(d.System)) {
		return 0
	}
	switch {
	case strings.HasSuffix(d.Name, "/docs/design.md"):
		return 4
	case strings.HasSuffix(d.Name, "/docs/acceptance.md"), strings.HasSuffix(d.Name, "/docs/architecture.md"):
		return 2
	}
	return 1
}

// Prefer an owning system over another document that only mentions it.
// Scope and access filtering, scores and the candidate set are unchanged.
func systemMatch(d Doc, words []string) int {
	if d.System == "" {
		return 0
	}
	owner := strings.ToLower(d.System)
	short := owner[strings.LastIndexByte(owner, '-')+1:]
	if !slices.Contains(words, owner) && (len(short) < 3 || !slices.Contains(words, short)) {
		return 0
	}
	if strings.HasSuffix(d.Name, "/docs/design.md") {
		return 2
	}
	return 1
}

// Match the user's terms independently of derived category tags and scope.
func hasTopicMatch(topic, doc *Doc, relevance Breakdown, identifiers []string) bool {
	if relevance.Sem >= 60 {
		return true
	}
	if len(identifiers) == 0 {
		return scoreKw(topic, doc) >= 8
	}
	// Preserve names such as JEV or Scheme when they occur within a longer question.
	identity := Tokenize(doc.Kind + " " + doc.Title + " " + doc.Name)
	return slices.ContainsFunc(identifiers, func(word string) bool {
		return slices.Contains(identity, word) || slices.Contains(doc.Keywords, word)
	})
}

// whyOf 确定性归因。
func whyOf(q, d *Doc, bd Breakdown) string {
	var parts []string
	shared := sharedTags(q, d)
	if len(shared) > 0 {
		keys := make([]string, 0, len(shared))
		for _, t := range shared {
			keys = append(keys, t.Key())
		}
		parts = append(parts, "tag 命中 "+strings.Join(keys, ","))
	}
	if bd.Aff >= 30 {
		parts = append(parts, "同类型 tag 亲和")
	}
	if bd.Kw >= 20 {
		parts = append(parts, "标题/关键词重合")
	}
	if bd.Scope >= 50 {
		parts = append(parts, "scope 同域")
	}
	if len(parts) == 0 {
		return "弱相关（低分入榜）"
	}
	return strings.Join(parts, "；")
}

// sharedTags 双方共享 tag（query 通配类型按名匹配）。
func sharedTags(a, b *Doc) []Tag {
	var out []Tag
	for _, t := range a.Tags {
		if containsTag(b.Tags, t) && !containsTag(out, t) {
			if bt := matchTag(b.Tags, t); bt != (Tag{}) {
				out = append(out, bt)
			} else {
				out = append(out, t)
			}
		}
	}
	return out
}

// matchTag 取 b 侧实际命中的 tag（形态归 b——投影真实 tagType）。
func matchTag(tags []Tag, t Tag) Tag {
	for _, x := range tags {
		if x.Tag == t.Tag {
			return x
		}
	}
	return Tag{}
}

// DocView /v1/context/index 投影行。
type DocView struct {
	DesignOwner
	Kind           string   `json:"kind"`
	Scope          string   `json:"scope"`
	Name           string   `json:"name"`
	Title          string   `json:"title,omitempty"`
	RV             int64    `json:"rv,omitempty"`
	Importance     int      `json:"importance,omitempty"`
	HumanScore     *int     `json:"humanScore,omitempty"`     // ？0–100 人工锚定分（nil=未评分，与 0 分区分）
	EmpiricalDelta float64  `json:"empiricalDelta,omitempty"` // Δ_emp（w_div 折扣后的经验项；0=未挂载/无归因）
	Tags           []string `json:"tags"`
	Related        []string `json:"related,omitempty"`
	Owner          string   `json:"-"`
	AccessScope    string   `json:"-"`
	Stale          bool     `json:"stale,omitempty"` // trace 派生（下游设计 rv 推进→上游实现 stale——R-DOC-9）
}

// Project 索引投影（scope 前缀过滤 + tagType 过滤；scope 空=全量）。
func (ix *Index) Project(scope, tagType string) []DocView {
	ix.mu.RLock()
	all := make([]*Doc, 0, len(ix.docs))
	for _, d := range ix.docs {
		all = append(all, d)
	}
	ix.mu.RUnlock()
	sort.Slice(all, func(i, j int) bool { return all[i].Key() < all[j].Key() })
	out := make([]DocView, 0, len(all))
	for _, d := range all {
		if scope != "" && !scopeMatches(d.Scope, scope) {
			continue
		}
		view := DocView{
			DesignOwner: d.DesignOwner,
			Kind:        d.Kind, Scope: d.Scope, Name: d.Name, Title: d.Title, Importance: d.Importance,
			HumanScore: d.HumanScore, Tags: tagKeys(d.Tags), Related: append([]string(nil), d.Related...),
			Owner: d.Owner, AccessScope: d.AccessScope, RV: d.RV,
		}
		if evo := ix.Evolution(); evo != nil {
			view.EmpiricalDelta = Round1(evo.Delta(d.Key()))
		}
		if tagType != "" && !hasTagType(d.Tags, tagType) {
			continue
		}
		// stale 派生（零写路径）：本对象 implements/verifies 指向的上游现 rv 推进过 designRev → stale。
		if st, any := ix.deriveStale(d); any {
			view.Stale = st
		}
		out = append(out, view)
	}
	return out
}

// scopeMatches scope 过滤：前缀同域（段边界；空=全量）。
func scopeMatches(docScope, want string) bool {
	if want == "" {
		return true
	}
	return docScope == want || isScopePrefix(want, docScope)
}

func tagKeys(tags []Tag) []string {
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		out = append(out, t.Key())
	}
	sort.Strings(out)
	return out
}

func hasTagType(tags []Tag, typ string) bool {
	for _, t := range tags {
		if t.TagType == typ {
			return true
		}
	}
	return false
}

// parseTagList "tagType:tag" / "tag" 逗号清单 → Tag 对（tagType 缺省=通配空）。
func parseTagList(raw []string) []Tag {
	out := make([]Tag, 0, len(raw))
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if typ, tag, found := strings.Cut(item, ":"); found && typ != "" && tag != "" {
			out = append(out, Tag{Tag: tag, TagType: typ})
		} else {
			out = append(out, Tag{Tag: item})
		}
	}
	return out
}
