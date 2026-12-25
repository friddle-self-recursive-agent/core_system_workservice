// workflow422.go —— 「对话创建 workflow」对象化通路子型（issue #422）。
//
// 缺口收口（对照 issue 正文）：句式「我想创建一个工作流（专门处理 X）」应路由到
// 对象化通路（Proposal/WorkflowDesign 草稿创建），此前落 chat-direct 纯聊天——
// 零抽取、零询问形态、零对象留痕。
//
// 交付：
//  1. 句式词表（创建/建一个/新建/建个/建立/搭一个 + 工作流/workflow）→
//     workflow-creation 意图子型（RouteMode 单点判——mode.go 消费本文件）；
//  2. 目标形态（专门处理/用来处理/用于/处理/负责…）→ Y 处理诉求抽取，进草稿对象
//     spec/目标字段（goal/title）；
//  3. 建草稿对象：intake SessionRecord（kind=WorkflowDesign 优先，scheme 未注册回退
//     Proposal——对象化留痕面同源），响应带 plan 模板 + 对象指针（kind/scope/name/
//     sessionId）——后续 Generate/Apply 走既有提交通道（#423 会话确认对接同一面）。
//
// 判错可一句话纠正：子型只吃明确句式词表（创建词 × 工作流词同现），判错即回裸对话，
// 零副作用（「这就是聊天」纠正形态照常优先）。
package intake

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// 形态与路由词（#422 单点声明——RouteMode 消费面与本文件同源）。
const (
	IntakeModeWorkflowCreation = "workflow-creation" // 对话创建 workflow 子型
	RoutedWorkflowCreation     = "workflow-creation" // 路由去向词（对象化草稿通路）

	// DraftScope 草稿对象缺省 scope（消费面可覆写）。
	DraftScope = "global"
)

// creationVerbs 创建动词词表（中英混排——新增口头禅只扩本表）。
var creationVerbs = []string{"创建", "新建", "建一个", "建个", "建立", "搭一个", "搭个", "做一个", "create", "new a"}

// workflowNouns 工作流名词词表（中英混排）。
var workflowNouns = []string{"工作流", "workflow"}

// goalMarkers 目标形态表（按序取首个命中——长词优先语义更具体）。
var goalMarkers = []string{"专门处理", "用来处理", "用于处理", "来处理", "负责处理", "处理", "负责", "用于", "用来", "for"}

// WorkflowCreationIntent 一条「创建 workflow」意图（形态解析产物）。
type WorkflowCreationIntent struct {
	Goal string `json:"goal"`          // Y——工作流要处理的诉求（进 spec/目标字段）
	Raw  string `json:"raw,omitempty"` // 原句（留痕）
	Has  bool   `json:"hasGoal"`       // 目标形态是否已给出（缺=草稿仍建，goal 留问）
}

// ObjectPointer 草稿对象指针（响应面留痕——消费面据此走 Generate/Apply）。
type ObjectPointer struct {
	Kind      string `json:"kind"`
	Scope     string `json:"scope"`
	Name      string `json:"name"`
	SessionID string `json:"sessionId"`
}

// WorkflowCreationPlan 「创建 workflow」专用 plan 模板（#422 路由产物——草稿对象化，
// 不落 chat-direct 纯聊天）。
type WorkflowCreationPlan struct {
	Steps  []PlanStep              `json:"steps"`
	Intent *WorkflowCreationIntent `json:"intent,omitempty"`
	Object *ObjectPointer          `json:"object,omitempty"` // 草稿对象指针
	Note   string                  `json:"note,omitempty"`
}

// WorkflowCreationCommand 用于对话直达入口。只有直接要求创建工作流时才接管，
// “介绍如何创建工作流”或“创建文档介绍工作流”仍由对话模型回答。
func WorkflowCreationCommand(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	for _, verb := range creationVerbs {
		rest, ok := strings.CutPrefix(text, verb)
		if !ok {
			continue
		}
		rest = strings.TrimSpace(rest)
		for _, prefix := range []string{"一个", "一条", "个", "a "} {
			if strings.HasPrefix(rest, prefix) {
				rest = strings.TrimSpace(strings.TrimPrefix(rest, prefix))
				break
			}
		}
		for _, noun := range workflowNouns {
			if strings.HasPrefix(rest, noun) {
				return true
			}
		}
	}
	return false
}

// MatchWorkflowCreation 句式形态判定（中英混排）：创建动词 × 工作流名词同现即命中。
// 判据单点：两词表同现——新增句式只扩本文件词表。
func MatchWorkflowCreation(msg string) (*WorkflowCreationIntent, bool) {
	m := strings.ToLower(strings.TrimSpace(msg))
	if m == "" {
		return nil, false
	}
	verbHit := ""
	for _, v := range creationVerbs {
		if strings.Contains(m, v) {
			verbHit = v
			break
		}
	}
	if verbHit == "" {
		return nil, false
	}
	nounHit := false
	for _, n := range workflowNouns {
		if strings.Contains(m, n) {
			nounHit = true
			break
		}
	}
	if !nounHit {
		return nil, false
	}
	goal, has := extractGoal(strings.TrimSpace(msg))
	return &WorkflowCreationIntent{Goal: goal, Raw: strings.TrimSpace(msg), Has: has}, true
}

// extractGoal 目标形态抽取：首个 goalMarker 之后的文本即 Y 处理诉求
// （句尾标点剥离；无 marker=空 goal，草稿照建目标留问——只问缺失形态）。
func extractGoal(msg string) (string, bool) {
	low := strings.ToLower(msg)
	// 按 marker 长度降序匹配（「专门处理」先于「处理」——长词优先语义更具体）。
	markers := append([]string(nil), goalMarkers...)
	sort.SliceStable(markers, func(i, j int) bool { return len(markers[i]) > len(markers[j]) })
	for _, mk := range markers {
		idx := strings.Index(low, mk)
		if idx < 0 {
			continue
		}
		goal := strings.TrimSpace(msg[idx+len(mk):])
		goal = strings.Trim(goal, "。！？!?.、,，;；\"'`（）()：:的")
		if goal != "" {
			return goal, true
		}
		return "", false
	}
	return "", false
}

// workflowCreationPlan 固定四步模板（顺序即路由承诺：草稿→补全→dry-run→确认入库）。
func workflowCreationPlan() []PlanStep {
	return []PlanStep{
		{Name: "draft-create", Title: "建草稿会话", Detail: "目标 kind=Workflow 草稿建档——goal/title/summary 全部来自用户原话（零模板示例值）"},
		{Name: "field-fill", Title: "字段补全", Detail: "缺什么问什么（处理诉求 goal——来自原话，不落示例值）"},
		{Name: "dry-run", Title: "三重 dry-run", Detail: "R-PUB lint + Workflow spec 准入 + 权限预检（GenerateWorkflow 同闸门）"},
		{Name: "confirm-apply", Title: "确认物化", Detail: "确认形态（确认/可以/提交/就这样）→ 直接物化 Workflow 对象（/v1/workflows 可见）+ Proposal 留痕同批"},
	}
}

// draftKind 草稿对象 kind（#425 收口）：workflow-creation 子型确认终点=物化 Workflow
// 对象——草稿 kind 即目标 kind=Workflow（scheme 注册判定）；未注册回退 Proposal
// （对象化留痕面同源——零编造，物化通路 workflow425.go 在该回退面不激活）。
func (e *Engine) draftKind() string {
	if e.Sch != nil {
		if _, err := e.Sch.Lookup(schemelib.KindWorkflow); err == nil {
			return schemelib.KindWorkflow
		}
		if _, err := e.Sch.Lookup(schemelib.KindProposal); err == nil {
			return schemelib.KindProposal
		}
	}
	return schemelib.KindProposal
}

// CompleteDefaults 提交前补缺（#423 确认形态面——「确认/就这样」=接受默认值与示例，
// R-UX-1 缺省形态同源）：必填字段仍空时填 scheme 缺省/示例。返回已补字段名清单
// （回话如实注记——用户知道哪些是推断值）。调用方持锁面（chat 提交通道）不要求：
// 本方法自持 e.mu。
func (e *Engine) CompleteDefaults(sessionID string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	sess, ok := e.sessions[sessionID]
	if !ok || sess == nil || e.Sch == nil {
		return nil
	}
	// #425 红线：workflow-creation 子型不吃 scheme 示例值（模板示例污染源头关死——
	// 物化走 GenerateWorkflow 原话通路），通用会话行为零翻转。
	if sess.Sources["origin"] == WorkflowCreationOrigin {
		return nil
	}
	k, err := e.Sch.Lookup(sess.Kind)
	if err != nil {
		return nil
	}
	flatW := flattenWidgets(k.Name, k.Widgets)
	filled := []string{}
	for _, w := range flatW {
		if !isEmptyValue(sess.Fields[w.Path]) {
			continue
		}
		val := w.Default
		if isEmptyValue(val) {
			if w.Widget == "list" {
				val = parseListText(w.Example)
			} else {
				val = w.Example
			}
		}
		if isEmptyValue(val) {
			continue // 缺省也缺=留问（不编造）
		}
		sess.Fields[w.Path] = val
		sess.Sources[w.Path] = "default"
		filled = append(filled, w.Path)
	}
	if len(filled) > 0 {
		sess.UpdatedAt = time.Now().UTC()
		e.persistSessionLocked(sess)
	}
	return filled
}

// workflowCreationTurn 「创建 workflow」子型一轮（Turn 消费面）：句式解析 → 建草稿
// 会话（对象化留痕）→ plan 模板 + 对象指针出对话。调用方持 e.mu 锁（Turn 同步面）。
func (e *Engine) workflowCreationTurn(ctx context.Context, req TurnRequest, intent *WorkflowCreationIntent) *TurnResponse {
	kind := e.draftKind()
	now := time.Now().UTC()
	proposer := "console-operator"
	if req.Subject != nil && strings.TrimSpace(req.Subject.User) != "" {
		proposer = strings.TrimSpace(req.Subject.User)
	}

	// 既有草稿会话续行（同会话多轮补全目标——纠正/补充不丢单不丢稿）。
	sess, _ := e.sessions[req.SessionID]
	if sess == nil {
		sid := req.SessionID
		if sid == "" {
			sid = fmt.Sprintf("wf-sess-%s-%d", now.Format("20060102-150405"), e.seq.Add(1))
		}
		scope := strings.TrimSpace(req.Scope)
		if scope == "" {
			scope = DraftScope
		}
		sess = &SessionRecord{
			SessionID: sid,
			Kind:      kind,
			Scope:     scope,
			Proposer:  proposer,
			Fields:    make(map[string]any),
			Sources:   make(map[string]string),
			CreatedAt: now,
			UpdatedAt: now,
		}
		e.sessions[sid] = sess
	}
	if sess.Kind == "" {
		sess.Kind = kind
	}
	if req.Scope != "" {
		sess.Scope = strings.TrimSpace(req.Scope)
	}
	sess.Proposer = proposer
	sess.Turns++
	sess.UpdatedAt = now
	// #425 子型标记（确认通路分流单点判——GenerateWorkflow/CompleteDefaults 短路依据）。
	if sess.Sources == nil {
		sess.Sources = make(map[string]string)
	}
	sess.Sources["origin"] = WorkflowCreationOrigin

	// Y 处理诉求进 spec/目标字段（goal/title/summary 全部来自用户原话——#425 模板
	// 示例值红线：不落任何 scheme 示例形态，CompleteDefaults 对本子型短路）。
	extracted := map[string]any{}
	if intent.Has {
		sess.Fields["goal"] = intent.Goal
		sess.Sources["goal"] = "extracted"
		extracted["goal"] = intent.Goal
		if sess.Fields["title"] == nil || strings.TrimSpace(fmt.Sprint(sess.Fields["title"])) == "" {
			sess.Fields["title"] = "工作流：" + intent.Goal
			sess.Sources["title"] = "extracted"
			extracted["title"] = sess.Fields["title"]
		}
		if sess.Fields["summary"] == nil || strings.TrimSpace(fmt.Sprint(sess.Fields["summary"])) == "" {
			sess.Fields["summary"] = intent.Goal // 原话即目标摘要——零模板示例
			sess.Sources["summary"] = "extracted"
			extracted["summary"] = sess.Fields["summary"]
		}
		if sess.Fields["acceptance"] == nil {
			sess.Fields["acceptance"] = []string{"处理诉求可执行：" + intent.Goal}
			sess.Sources["acceptance"] = "extracted"
		}
	}
	if sess.Name == "" {
		goalStr, _ := sess.Fields["goal"].(string)
		if goalStr == "" {
			titleStr, _ := sess.Fields["title"].(string)
			goalStr = titleStr
		}
		sess.Name = deriveWorkflowSlug(goalStr, sess.SessionID)
	}
	if req.Name != "" {
		sess.Name = strings.TrimSpace(req.Name)
	}

	e.persistSessionLocked(sess)

	plan := &WorkflowCreationPlan{
		Steps:  workflowCreationPlan(),
		Intent: intent,
		Object: &ObjectPointer{Kind: sess.Kind, Scope: sess.Scope, Name: sess.Name, SessionID: sess.SessionID},
	}
	if !intent.Has {
		plan.Note = "目标形态缺席——草稿已建档，goal 留问（请补一句「专门处理 X」）"
	}
	return &TurnResponse{
		SessionID: sess.SessionID,
		Kind:      sess.Kind,
		Scope:     sess.Scope,
		Name:      sess.Name,
		Proposer:  sess.Proposer,
		Turns:     sess.Turns,
		Mode:      IntakeModeWorkflowCreation,
		Routed:    RoutedWorkflowCreation,
		Reply:     workflowCreationReply(plan),
		Plan:      plan,
		Extracted: extracted,
		Fields:    cloneMap(sess.Fields),
	}
}

// workflowCreationReply 回复词组装。
func workflowCreationReply(p *WorkflowCreationPlan) string {
	o := p.Object
	s := fmt.Sprintf("已路由对象化通路（#422/#425 workflow-creation）：为「创建一个工作流」建了草稿会话 %s（会话 %s）——确认终点=直接物化 Workflow 对象（goal/title/summary 全部来自你的原话，不落模板示例值；四步：%s）。",
		o.Kind+"/"+o.Scope+"/"+o.Name, o.SessionID, stepNames(p.Steps))
	if p.Intent != nil && p.Intent.Has {
		s += " 目标：" + p.Intent.Goal + "。"
	} else {
		s += " 目标诉求未给出——请补一句「专门处理 X」。"
	}
	s += " 尚未入库——确认形态（确认/可以/提交/就这样）触发提交通道。"
	return s
}
