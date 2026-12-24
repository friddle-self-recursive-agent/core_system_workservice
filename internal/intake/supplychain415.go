// supplychain415.go —— 供给端变更意图子型（issue #415，#414 验收场景的对话流程改造件）。
//
// 缺口收口（对照 issue 正文）：
//  1. #407 三模式（chat-direct/submit-task/edit-doc）无「供给端变更」子型——句式
//     「把 workflow X 的 agent/executor 改成 Y」应路由专用 plan 模板，不建普通 Proposal；
//  2. market 检索动作形态 market-lookup——读 fio_market index.json（serves 意图标签 +
//     关键词匹配），候选组件清单进对话；
//  3. market 命中多个候选的询问形态 choose-component——列表 + 默认项，用户点选后继续。
//
// plan 模板（固定五步，顺序即路由承诺）：
//
//	market-lookup → choose-component → component-install（#416 安装单钩子，本单留形态空实现）
//	→ workflow-ref-change（改 workflow spec.<slot> ref）→ paired-apply（成对 Apply）。
//
// 判错可一句话纠正：子型只吃明确句式词表（agent/executor/供给端/改成），判错即回
// 裸对话/既有模式，零副作用（不建会话不落对象）。
package intake

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// 形态与路由词（#415 单点声明——RouteMode 消费面与本文件同源）。
const (
	IntakeModeSupplyChainChange = "supply-chain-change" // 供给端变更子型
	RoutedSupplyChain           = "supply-chain"        // 路由去向词（专用 plan 模板通路）

	// plan 模板五步形态（顺序即路由承诺）。
	PlanStepMarketLookup      = "market-lookup"       // market 检索动作形态
	PlanStepChooseComponent   = "choose-component"    // 候选>1 的结构化询问形态
	PlanStepComponentInstall  = "component-install"   // 组件安装钩子（#416——本单形态占位）
	PlanStepWorkflowRefChange = "workflow-ref-change" // 改 workflow spec.<slot> ref
	PlanStepPairedApply       = "paired-apply"        // 成对 Apply

	// MarketIndexURL fio_market index.json 拉取源（装配面可覆写——测试注入）。
	MarketIndexURL = "https://raw.githubusercontent.com/friddle-self-recursive-agent/fio_market/main/index.json"

	// Slot 形态（workflow 供给端插槽）。
	SlotAgent    = "agent"
	SlotExecutor = "executor"
)

// slotWords 插槽词表（中英混排——新增口头禅只扩本表）。
var slotWords = map[string][]string{
	SlotAgent:    {"agent", "智能体", "供给端"},
	SlotExecutor: {"executor", "执行器", "执行端"},
}

// 变更动词词表（中英混排）。
var changeVerbs = []string{"改成", "换成", "改为", "切换为", "切到", "换作", "变更为"}

// 句式正则（中英混排两组）：
//
//	组 1（中文主语序）：[把|将] [workflow X] 的 <slot> <动词> Y
//	组 2（英文语序）：change|switch|set [workflow] X's <slot> to|into Y
//
// X 捕获组可空（不带名=默认当前 workflow——形态即口径，消费面补名）。
var (
	supplyChangeZhRe = regexp.MustCompile(
		`(?i)(?:把|将)\s*(?:workflow\s*|工作流\s*)?([\p{Han}\w\-\.@/]*)\s*的?\s*(agent|executor|智能体|执行器|执行端|供给端)\s*(?:改成|换成|改为|切换为|切到|换作|变更为|to|into|->|→)\s*(.+)`)
	supplyChangeEnRe = regexp.MustCompile(
		`(?i)(?:change|switch|set)\s+(?:workflow\s+)?([\w\-\.@/]+)'?s?\s+(agent|executor)\s+(?:to|into)\s+(.+)`)
)

// SupplyChangeIntent 一条供给端变更意图（形态解析产物）。
type SupplyChangeIntent struct {
	Workflow string `json:"workflow,omitempty"` // 目标 workflow 名（空=默认当前）
	Slot     string `json:"slot"`               // agent | executor
	Target   string `json:"target"`             // Y——要换成什么（意图关键词）
	Raw      string `json:"raw,omitempty"`      // 原句（留痕）
}

// MatchSupplyChainChange 句式形态判定（中英混排）：命中=供给端变更子型。
// 判据单点：slot 词表 + 变更动词词表 + 正则两组——新增句式只扩本文件词表。
func MatchSupplyChainChange(msg string) (*SupplyChangeIntent, bool) {
	m := strings.TrimSpace(msg)
	if m == "" {
		return nil, false
	}
	pick := func(wf, slot, target string) *SupplyChangeIntent {
		wf = strings.Trim(wf, " 的")
		wf = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(wf), "的"))
		if strings.EqualFold(wf, "workflow") || wf == "工作流" {
			wf = "" // 裸「workflow 的 agent」=不带名默认当前
		}
		return &SupplyChangeIntent{Workflow: wf, Slot: normalizeSlot(slot), Target: cleanTarget(target), Raw: m}
	}
	if sub := supplyChangeZhRe.FindStringSubmatch(m); sub != nil {
		return pick(sub[1], sub[2], sub[3]), true
	}
	if sub := supplyChangeEnRe.FindStringSubmatch(m); sub != nil {
		return pick(sub[1], sub[2], sub[3]), true
	}
	return nil, false
}

// normalizeSlot 插槽形态归一（中英混排 → agent|executor）。
func normalizeSlot(w string) string {
	low := strings.ToLower(strings.TrimSpace(w))
	for slot, words := range slotWords {
		for _, word := range words {
			if low == word || strings.EqualFold(low, word) {
				return slot
			}
		}
	}
	if strings.Contains(low, "agent") {
		return SlotAgent
	}
	return SlotExecutor
}

// cleanTarget 目标词清洗（句尾标点/引号剥离）。
func cleanTarget(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "。！？!?.、,，;；\"'`")
	return strings.TrimSpace(s)
}

/* ---------------------------------------------------------------- market-lookup 形态 */

// MarketItem fio_market index.json 单条目（形态同源——字段缺席不编造）。
type MarketItem struct {
	Name        string   `json:"name"`
	Category    string   `json:"category,omitempty"`
	Type        string   `json:"type,omitempty"`
	Origin      string   `json:"origin,omitempty"`
	Package     string   `json:"package,omitempty"`
	Version     string   `json:"version,omitempty"`
	Entry       string   `json:"entry,omitempty"`
	Description string   `json:"description,omitempty"`
	SubmittedBy string   `json:"submittedBy,omitempty"`
	Serves      []string `json:"serves,omitempty"` // serves 意图标签（匹配面一等字段）
}

// MarketIndex fio_market index.json 顶层形态。
type MarketIndex struct {
	SchemaVersion int          `json:"schemaVersion"`
	UpdatedAt     string       `json:"updatedAt,omitempty"`
	Items         []MarketItem `json:"items"`
}

// MarketCandidate 一条 market 候选组件（choose-component 询问形态选项同源）。
type MarketCandidate struct {
	Name        string   `json:"name"`
	Type        string   `json:"type,omitempty"`
	Category    string   `json:"category,omitempty"`
	Description string   `json:"description,omitempty"`
	Package     string   `json:"package,omitempty"`
	Serves      []string `json:"serves,omitempty"`
	Score       int      `json:"score"`             // 匹配度（命中词数——排序判据）
	Default     bool     `json:"default,omitempty"` // 默认项（choose-component 列表首位）
}

// fetchMarketIndex 默认拉取面（HTTP GET index.json，10s 超时）。
func fetchMarketIndex(ctx context.Context) (*MarketIndex, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, MarketIndexURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fio_market index 拉取 HTTP %d", resp.StatusCode)
	}
	var idx MarketIndex
	if err := json.NewDecoder(resp.Body).Decode(&idx); err != nil {
		return nil, fmt.Errorf("fio_market index 解析失败：%w", err)
	}
	return &idx, nil
}

// marketLookup market 检索动作形态（#415 缺口 2）：按 serves 意图标签 + 关键词
// 匹配 index 条目，返回候选清单（score 降序，并列保原序稳定）。零命中=空清单
// （诚实缺席不编造——消费面回「market 无候选」词）。
func marketLookup(ctx context.Context, fetch func(context.Context) (*MarketIndex, error), intent *SupplyChangeIntent) ([]MarketCandidate, error) {
	if fetch == nil {
		fetch = fetchMarketIndex
	}
	idx, err := fetch(ctx)
	if err != nil {
		return nil, err
	}
	if idx == nil {
		return nil, nil
	}
	keywords := intentKeywords(intent)
	out := make([]MarketCandidate, 0, len(idx.Items))
	for _, it := range idx.Items {
		score := matchScore(it, keywords)
		if score <= 0 {
			continue
		}
		out = append(out, MarketCandidate{
			Name: it.Name, Type: it.Type, Category: it.Category,
			Description: it.Description, Package: it.Package,
			Serves: append([]string(nil), it.Serves...), Score: score,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > 0 {
		out[0].Default = true // 默认项=列表首位（choose-component 形态口径）
	}
	return out, nil
}

// intentKeywords 意图关键词族（Y 原词 + 分词碎片 + 插槽词——serves 标签匹配面）。
func intentKeywords(intent *SupplyChangeIntent) []string {
	if intent == nil {
		return nil
	}
	words := []string{}
	add := func(s string) {
		s = strings.ToLower(strings.TrimSpace(s))
		if s != "" {
			words = append(words, s)
		}
	}
	add(intent.Target)
	for _, frag := range strings.FieldsFunc(intent.Target, func(r rune) bool {
		return r == '-' || r == '_' || r == '/' || r == ' ' || r == '.'
	}) {
		add(frag)
	}
	add(intent.Slot)
	return words
}

// matchScore 单条目匹配度（serves 标签命中 ×2 + 名称/描述/类目关键词命中 ×1）。
func matchScore(it MarketItem, keywords []string) int {
	if len(keywords) == 0 {
		return 0
	}
	servesLow := make([]string, 0, len(it.Serves))
	for _, s := range it.Serves {
		servesLow = append(servesLow, strings.ToLower(s))
	}
	score := 0
	for _, kw := range keywords {
		kw = strings.ToLower(kw)
		if kw == "" {
			continue
		}
		for _, s := range servesLow {
			if s == kw || strings.Contains(s, kw) {
				score += 2
				break
			}
		}
		hay := strings.ToLower(it.Name + " " + it.Description + " " + it.Category + " " + it.Type)
		if strings.Contains(hay, kw) {
			score++
		}
	}
	return score
}

/* ---------------------------------------------------------------- plan 模板形态 */

// PlanStep plan 模板单步（形态即步骤；hook=true=外部装配单钩子位）。
type PlanStep struct {
	Name   string `json:"name"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Hook   bool   `json:"hook,omitempty"` // #416 component-install 钩子位（本单形态占位）
}

// RefChange workflow ref 改写意图（paired-apply 的成对面之一）。
type RefChange struct {
	Kind  string `json:"kind"`  // Workflow
	Name  string `json:"name"`  // 目标 workflow（空=默认当前——消费面补名）
	Field string `json:"field"` // spec.agent | spec.executor
	To    string `json:"to"`    // 换成什么（候选组件名/用户指定词）
}

// ComponentAsk choose-component 结构化询问形态（#415 缺口 3——候选>1 时出）。
type ComponentAsk struct {
	Question string            `json:"question"`
	Options  []MarketCandidate `json:"options"`
	Default  string            `json:"default"` // 默认项名（用户不选即用它）
}

// SupplyChangePlan 供给端变更专用 plan 模板（#415 路由产物——不建普通 Proposal）。
type SupplyChangePlan struct {
	Steps      []PlanStep          `json:"steps"`
	Intent     *SupplyChangeIntent `json:"intent,omitempty"`
	Candidates []MarketCandidate   `json:"candidates,omitempty"`
	Ask        *ComponentAsk       `json:"ask,omitempty"` // 候选>1 的询问形态
	RefChanges []RefChange         `json:"refChanges,omitempty"`
	ApplyPair  []string            `json:"applyPair,omitempty"` // 成对 Apply 清单
	Note       string              `json:"note,omitempty"`
}

// supplyChangePlan 固定五步模板（顺序即路由承诺；component-install 为 #416 钩子位）。
func supplyChangePlan() []PlanStep {
	return []PlanStep{
		{Name: PlanStepMarketLookup, Title: "market 检索", Detail: "读 fio_market index.json（serves 意图标签+关键词匹配）出候选组件清单"},
		{Name: PlanStepChooseComponent, Title: "组件点选", Detail: "候选>1 出结构化询问（列表+默认项），用户点选后继续"},
		{Name: PlanStepComponentInstall, Title: "组件安装", Detail: "component-install 钩子（#416 安装单接线——本单形态占位，空实现）", Hook: true},
		{Name: PlanStepWorkflowRefChange, Title: "改 workflow ref", Detail: "workflow spec.<slot> ref 指向选中组件"},
		{Name: PlanStepPairedApply, Title: "成对 Apply", Detail: "workflow ref 改写与组件对象成对 Apply（不落半边）"},
	}
}

// supplyChainTurn 供给端变更子型一轮（Turn 消费面）：形态解析 → market-lookup →
// choose-component 询问（候选>1）→ plan 模板出对话。零文档会话挂载（不建普通 Proposal）。
func (e *Engine) supplyChainTurn(ctx context.Context, req TurnRequest, intent *SupplyChangeIntent) *TurnResponse {
	resp := &TurnResponse{Mode: IntakeModeSupplyChainChange, Routed: RoutedSupplyChain,
		SessionID: req.SessionID, Extracted: map[string]any{}}
	plan := &SupplyChangePlan{Steps: supplyChangePlan(), Intent: intent}
	resp.Extracted["intent"] = intent

	cands, err := marketLookup(ctx, e.MarketFetch, intent)
	if err != nil {
		plan.Note = fmt.Sprintf("market-lookup 未命中通路（%v）——候选空清单，形态照出（诚实缺席不编造）", err)
	} else {
		plan.Candidates = cands
		switch {
		case len(cands) == 0:
			plan.Note = "market 无候选——无 serves/关键词命中；可换目标词重说或手动指定组件名"
		case len(cands) == 1:
			plan.Note = "market 唯一候选：" + cands[0].Name + "（默认项直选）"
		default:
			plan.Ask = &ComponentAsk{
				Question: fmt.Sprintf("market 命中 %d 个候选组件（供给端%s）——点选后继续（不选即默认项）", len(cands), slotLabel(intent.Slot)),
				Options:  cands,
				Default:  cands[0].Name,
			}
			plan.Note = "候选>1——choose-component 结构化询问已出（列表+默认项）"
		}
	}
	chosen := intent.Target
	if len(cands) > 0 {
		chosen = cands[0].Name // 默认项（用户点选后由后续轮覆写——形态即口径）
	}
	plan.RefChanges = []RefChange{{
		Kind: schemelib.KindWorkflow, Name: intent.Workflow,
		Field: "spec." + intent.Slot, To: chosen,
	}}
	plan.ApplyPair = []string{
		fmt.Sprintf("Workflow %s（spec.%s ref 改写）", orDefault(intent.Workflow, "<当前 workflow>"), intent.Slot),
		"组件安装对象 " + chosen + "（component-install 产物——#416 接线）",
	}
	resp.Plan = plan
	resp.Reply = supplyChainReply(plan)
	return resp
}

// supplyChainReply 回复词组装。
func supplyChainReply(p *SupplyChangePlan) string {
	slot := slotLabel(p.Intent.Slot)
	wf := orDefault(p.Intent.Workflow, "当前 workflow")
	s := fmt.Sprintf("供给端变更子型（#415）：把 %s 的 %s 改成「%s」——已出专用 plan 模板（五步：%s）。不建普通 Proposal。",
		wf, slot, p.Intent.Target, stepNames(p.Steps))
	switch {
	case len(p.Candidates) == 0:
		s += " market 无候选（" + orDefault(p.Note, "未命中") + "）。"
	case len(p.Candidates) == 1:
		s += " market 唯一候选：" + p.Candidates[0].Name + "。"
	default:
		s += fmt.Sprintf(" market 命中 %d 个候选——请点选组件（默认：%s）。", len(p.Candidates), p.Ask.Default)
	}
	return s
}

func slotLabel(slot string) string {
	if slot == SlotExecutor {
		return "executor（执行端）"
	}
	return "agent（供给端）"
}

func stepNames(steps []PlanStep) string {
	parts := make([]string, 0, len(steps))
	for _, st := range steps {
		parts = append(parts, st.Name)
	}
	return strings.Join(parts, " → ")
}

func orDefault(s, dflt string) string {
	if strings.TrimSpace(s) == "" {
		return dflt
	}
	return s
}
