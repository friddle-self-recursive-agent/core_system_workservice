// evolution.go —— BUG-006/R-CTX-7 打分演化防护的读侧派生载体（多样性折扣 w_div +
// Δ_emp 经验项 + 三类归因结构化投影）。
//
// 设计依据：concepts/context.md §1.2③、§6 规则 7/10；rule/rule_ctx.md R-CTX-4/7；
// acceptance/bugs/bug.md BUG-006。红线：本包是**纯读侧派生**——不落库、不写对象正文、
// 不改 scheme；演化状态是进程内可丢弃可重建的派生面，权威仍是 repository 对象面。
//
// 公式闭合：
//
//	Importance(B) = clamp_{floor(level)..100}(α_L·I_base + α_H·I_human + Δ_emp(B))
//	Δ_emp(B) ∈ [-15,+15]（α_E 权重已折进封顶值，不再二次乘权重）；
//	Δ_emp 的 used_effective 贡献逐任务乘 w_div(T_i)=1-max_{j<i}Relevance(T_i,T_j)/100，
//	并叠加 EMA 均值回归（连续 5 个同域任务只升局部 tagRelevance，不刷全局 Importance）。
//
// L0 刚性保底 95 由 SynthesizeImportanceWithEmpirical 的 floor 机械保证（与 α 无关）。
package contextidx

import (
	"encoding/json"
	"math"
	"strings"
	"sync"
)

const (
	// AlphaEmpiricalCap Δ_emp 封顶（±15；context.md §1.2③ Δ_emp ∈ [-15,+15]）。
	AlphaEmpiricalCap = 15.0
	// DefaultHistory 参与 w_div 的近期任务窗口（验收口径=连续 5 个同域任务）。
	DefaultHistory = 5
	// DefaultEmaRetention EMA 保留率（每轮新贡献权重 1-0.60=0.40——均值回归防通胀）。
	DefaultEmaRetention = 0.60

	// 三类归因缺省贡献（rule_ctx.md R-CTX-7：used +5~+15 / irrelevant -5~-10 / missed 补打重点写入）。
	WeightUsedEffective     = 10.0
	WeightQueriedIrrelevant = 8.0
	WeightMissedInPhase1    = 5.0
	// WeightLocalTag 局部 tagRelevance 单次增减（局部高频只升本域 tag——不同全局 Importance 混账）。
	WeightLocalTag = 5.0
)

// AttributionKind 第三段归因闭合集（rule/rule_ctx.md 三词形，不自造第四类）。
type AttributionKind string

const (
	AttributionUsedEffective     AttributionKind = "used_effective"
	AttributionQueriedIrrelevant AttributionKind = "queried_irrelevant"
	AttributionMissedInPhase1    AttributionKind = "missed_in_phase1"
)

// TaskRef 任务身份（w_div 输入：与既往任务求 Relevance 的虚文档词形）。
// Key 缺省时按 Title+Tags+Scope 派生稳定键（同标题同 tag=同任务，不重复计分）。
type TaskRef struct {
	Key   string   `json:"key,omitempty"`
	Title string   `json:"title"`
	Tags  []string `json:"tags,omitempty"` // "tagType:tag" / "tag" 词形（与 FindQuery.Tags 同口径）
	Scope string   `json:"scope,omitempty"`
}

// identity 稳定任务键（显式 Key 优先；否则标题+标签+scope 拼串）。
func (t TaskRef) identity() string {
	if k := strings.TrimSpace(t.Key); k != "" {
		return k
	}
	tags := append([]string(nil), t.Tags...)
	sortStrings(tags)
	return strings.TrimSpace(t.Title) + "|" + strings.Join(tags, ",") + "|" + strings.TrimSpace(t.Scope)
}

// Doc 任务虚文档（复用全局 Relevance 纯函数——与 find 同标度，零新公式）。
func (t TaskRef) Doc() *Doc {
	tags := parseTagList(t.Tags)
	return &Doc{
		Title: t.Title, Tags: tags, Scope: t.Scope,
		Keywords: Tokenize(t.Title + " " + strings.Join(tagNames(tags), " ")),
	}
}

// sortStrings 原地字典序（避免引入 sort 依赖到本文件的轻量路径）。
func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// Attribution 单条归因记录（第三段 session 总结产出的结构化投影）。
type Attribution struct {
	Task   TaskRef         `json:"task"`
	Doc    string          `json:"doc"`              // kind/scope/name（或 ref 原文——解析不到不冒充键）
	Kind   AttributionKind `json:"kind"`             // 三类闭合集
	Reason string          `json:"reason,omitempty"` // 人话依据（可展开）
	Weight float64         `json:"weight,omitempty"` // 显式贡献值（0=按 Kind 缺省；负号由 Kind 决定）
	Local  bool            `json:"local,omitempty"`  // true=本条只升局部 tagRelevance，不进全局 Δ_emp
}

// AttributionReport 三类归因的结构化投影（JSON 键与词形一一对应——审计面直出）。
type AttributionReport struct {
	UsedEffective     []Attribution `json:"used_effective"`
	QueriedIrrelevant []Attribution `json:"queried_irrelevant"`
	MissedInPhase1    []Attribution `json:"missed_in_phase1"`
}

// ProjectAttributions 把一叠归因记录按三类分桶（不改顺序、不丢字段；未知 Kind 落
// queried_irrelevant 之外的静默丢弃通道——闭合集外不冒充数据）。
func ProjectAttributions(in []Attribution) AttributionReport {
	var rep AttributionReport
	for _, a := range in {
		switch a.Kind {
		case AttributionUsedEffective:
			rep.UsedEffective = append(rep.UsedEffective, a)
		case AttributionQueriedIrrelevant:
			rep.QueriedIrrelevant = append(rep.QueriedIrrelevant, a)
		case AttributionMissedInPhase1:
			rep.MissedInPhase1 = append(rep.MissedInPhase1, a)
		}
	}
	return rep
}

// JSON 人读/审计投影（键名=R-CTX-7 原始词形，不做驼峰改写）。
func (r AttributionReport) JSON() []byte {
	b, _ := json.Marshal(r) // 全为基本类型——不会失败
	return b
}

// EvolutionState 进程内演化状态（并发安全；可丢弃可重建，不写任何权威面）。
type EvolutionState struct {
	mu         sync.Mutex
	recent     []TaskRef // 近期任务（最近 maxHistory 个；w_div 的 j<i 历史）
	maxHistory int
	ema        float64
	delta      map[string]float64 // docKey → Δ_emp（夹取 ±15）
	local      map[string]float64 // docKey|tagKey → tagRelevance（局部高频，0–100 不进全局）
	last       AttributionReport  // 最近一批归因投影（读面可见）
	changed    []string           // 最近一批受影响的 docKey（增量重投影用）
}

// NewEvolutionState 建演化状态（maxHistory<=0=DefaultHistory；ema 越界=缺省）。
func NewEvolutionState(maxHistory int, ema float64) *EvolutionState {
	if maxHistory <= 0 {
		maxHistory = DefaultHistory
	}
	if ema <= 0 || ema >= 1 {
		ema = DefaultEmaRetention
	}
	return &EvolutionState{
		maxHistory: maxHistory, ema: ema,
		delta: map[string]float64{}, local: map[string]float64{},
	}
}

// DiversityDiscount 计算任务 T_i 的多样性折扣 w_div=1-max_{j<i}Relevance(T_i,T_j)/100。
// 无既往任务=1（首个任务不打折）；完全同质 Relevance=100 → 0；夹取 [0,1]。
// 同一 Key 的重复观测不自比（否则第二次同任务被自己压成 0——机械假象）。
func (e *EvolutionState) DiversityDiscount(task TaskRef) float64 {
	if e == nil {
		return 1
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.diversityLocked(task)
}

func (e *EvolutionState) diversityLocked(task TaskRef) float64 {
	td := task.Doc()
	id := task.identity()
	maxRel := 0.0
	for _, prev := range e.recent {
		if prev.identity() == id {
			continue
		}
		if s, _ := Relevance(td, prev.Doc()); s > maxRel {
			maxRel = s
		}
	}
	w := 1 - maxRel/100
	if w < 0 {
		return 0
	}
	if w > 1 {
		return 1
	}
	return w
}

// rememberLocked 任务入历史（窗口截断；同 Key 重复观测刷新位置但不重复占位）。
func (e *EvolutionState) rememberLocked(task TaskRef) {
	id := task.identity()
	kept := e.recent[:0]
	for _, p := range e.recent {
		if p.identity() != id {
			kept = append(kept, p)
		}
	}
	e.recent = append(kept, task)
	if len(e.recent) > e.maxHistory {
		e.recent = append([]TaskRef(nil), e.recent[len(e.recent)-e.maxHistory:]...)
	}
}

// Apply 一批归因原子落演化状态：逐任务按**入批前的历史**求 w_div，再按 doc 聚合 Δ_emp
// （EMA 均值回归 + ±15 封顶）。返回结构化投影；ChangedKeys 给出受影响的 doc 键。
func (e *EvolutionState) Apply(in []Attribution) AttributionReport {
	if e == nil {
		return ProjectAttributions(in)
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	rep := ProjectAttributions(in)
	e.last = rep
	e.changed = nil
	wByTask := map[string]float64{}
	touched := map[string]struct{}{}

	for _, a := range in {
		switch a.Kind {
		case AttributionUsedEffective, AttributionQueriedIrrelevant, AttributionMissedInPhase1:
		default:
			continue // 闭合集外不冒充
		}
		key := strings.TrimSpace(a.Doc)
		if key == "" {
			continue
		}
		id := a.Task.identity()
		w, seen := wByTask[id]
		if !seen {
			w = e.diversityLocked(a.Task) // 入批前历史（同批后续任务能看到前序任务）
			wByTask[id] = w
			e.rememberLocked(a.Task)
		}
		// 局部 tagRelevance（局部/全局解耦——同域高频只升本域 tag，不进 Δ_emp）。
		// used_effective.Local=true=本条只作局部提权；missed_in_phase1 补打当前任务 Tag；
		// queried_irrelevant 对本任务 Tag 降权（缓存裁剪）。全部夹取 [0,100]。
		localDelta := 0.0
		switch a.Kind {
		case AttributionUsedEffective:
			localDelta = WeightLocalTag
		case AttributionMissedInPhase1:
			localDelta = WeightLocalTag
		case AttributionQueriedIrrelevant:
			localDelta = -WeightLocalTag
		}
		for _, tag := range parseTagList(a.Task.Tags) {
			lk := key + "|" + tag.Key()
			next := e.local[lk] + localDelta
			if next < 0 {
				next = 0
			}
			if next > 100 {
				next = 100
			}
			e.local[lk] = next
		}

		contrib := contribution(a.Kind, a.Weight, w)
		if a.Kind == AttributionUsedEffective && a.Local {
			contrib = 0 // 显式局部归因不参与全局 Importance
		}
		old := e.delta[key]
		next := e.ema*old + (1-e.ema)*contrib
		if next > AlphaEmpiricalCap {
			next = AlphaEmpiricalCap
		}
		if next < -AlphaEmpiricalCap {
			next = -AlphaEmpiricalCap
		}
		if math.Abs(next-old) > 1e-9 {
			e.delta[key] = next
		}
		if _, ok := touched[key]; !ok {
			touched[key] = struct{}{}
			e.changed = append(e.changed, key)
		}
	}
	sortStrings(e.changed) // 确定性顺序（增量重投影/审计可复现）
	return rep
}

// contribution 单条归因的 Δ_emp 原始贡献（used 乘 w_div；负向归因不打折——
// 折扣只防「刷升」，不放大降权；missed_in_phase1 以小正贡献补打缓存）。
func contribution(kind AttributionKind, explicit, wDiv float64) float64 {
	var base float64
	switch kind {
	case AttributionUsedEffective:
		base = WeightUsedEffective * wDiv
	case AttributionQueriedIrrelevant:
		base = -WeightQueriedIrrelevant
	case AttributionMissedInPhase1:
		base = WeightMissedInPhase1
	default:
		return 0
	}
	if explicit != 0 {
		if kind == AttributionUsedEffective {
			if explicit < 0 {
				explicit = 0 // 正向归因不得反向刷负
			}
			return explicit * wDiv
		}
		if kind == AttributionQueriedIrrelevant && explicit > 0 {
			explicit = -explicit // 无关归因恒为降权（符号由 Kind 决定，不信调用方）
		}
		if kind == AttributionMissedInPhase1 && explicit < 0 {
			explicit = 0
		}
		return explicit
	}
	return base
}

// Delta 取文档经验项（无记录=0；夹取 ±15 不变量由 Apply 保证）。
func (e *EvolutionState) Delta(docKey string) float64 {
	if e == nil {
		return 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.delta[docKey]
}

// LocalTagRelevance 局部 tagRelevance 读数（docKey|tagKey 词形；未归因=0）。
// 只属于缓存派生面——不进 Importance、不写对象正文（局部/全局严格解耦）。
func (e *EvolutionState) LocalTagRelevance(docKey, tagKey string) float64 {
	if e == nil {
		return 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.local[docKey+"|"+tagKey]
}

// ChangedKeys 最近一批受影响的 doc 键快照（供 Index 增量重投影）。
func (e *EvolutionState) ChangedKeys() []string {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.changed...)
}

// LastReport 最近一批归因结构化投影（未 Apply=空，不冒充）。
func (e *EvolutionState) LastReport() AttributionReport {
	if e == nil {
		return AttributionReport{}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.last
}

// SynthesizeImportanceWithEmpirical 合成含经验项的 Importance（Δ_emp 已含 α_E 权重
// 且乘过 w_div；base/human 的 α_L/α_H 保持既有锚定口径——不改 H7 锁定值）。
// delta=0 时与 SynthesizeImportance 完全同值（无演化数据不冒充变化）。
func SynthesizeImportanceWithEmpirical(base int, level string, human *int, delta float64) int {
	out := SynthesizeImportance(base, level, human)
	if delta == 0 || math.IsNaN(delta) {
		return out
	}
	if delta > AlphaEmpiricalCap {
		delta = AlphaEmpiricalCap
	}
	if delta < -AlphaEmpiricalCap {
		delta = -AlphaEmpiricalCap
	}
	// 先在无 floor 的裸值上叠加经验项，再重新夹取 floor/100（L0 保底 95 不被负反馈挤出）。
	raw := synthesizeRaw(base, level, human) + delta
	out = int(math.Round(math.Max(0, math.Min(100, raw))))
	if strings.EqualFold(strings.TrimSpace(level), "L0") && out < L0Floor {
		out = L0Floor
	}
	return out
}

// synthesizeRaw 未夹取层级 floor 的合成裸值（与 SynthesizeImportance 同口径，
// 仅把 clamp 留给调用方——避免负经验项与 floor 次序反转）。
func synthesizeRaw(base int, level string, human *int) float64 {
	if base < 0 {
		base = 0
	}
	if base > 100 {
		base = 100
	}
	if base == 0 {
		if v, ok := levelBaseline[strings.ToUpper(strings.TrimSpace(level))]; ok {
			base = v
		}
	}
	val := float64(base)
	if human != nil {
		h := *human
		if h < 0 {
			h = 0
		}
		if h > 100 {
			h = 100
		}
		val = AlphaBase*float64(base) + AlphaHuman*float64(h)
	}
	return val
}
