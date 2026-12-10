// Package eventpub 事件发布面（v0.20 多类型事件注入面首段）：类型注册校验+来源强制
// +level 缺省投影+总线发布。设计依据：core_design/concepts/event.md 规则 8——
// 发布源三分类（connector watch / 引擎内部 / 人），发布权限域与 apply 写权限域分立
// （publish × events 资源域 ≠ write × 对象 scope），注入事件与引擎内部事件同一条
// 总线主干（去重/订阅派发/event_log 归档零旁路）；注入通道 source 由服务侧判定恒 human
// （来源标注是审计事实不是请求参数）；level 缺省=注册表 defaultLevel 投影；debug 级
// 不入库只进内存队列（规则 1b，eventbus 既有口径）。
package eventpub

import (
	"errors"
	"fmt"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventscope"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// 发布面哨兵错误（HTTP 投影：ErrNoType/ErrLevel/ErrSpec→400、ErrNotRegistered→404、
// ErrDenied→403；eventbus.ErrRejected 透传→400）。
var (
	// ErrNoType 缺事件类型（决策必须有事件类型——与 resolve 查询同口径）。
	ErrNoType = errors.New("eventpub: 缺 type（事件必有类型）")
	// ErrNotRegistered 类型未注册（事件只校验类型注册，event.md §2 边界；野类型拒绝）。
	ErrNotRegistered = errors.New("eventpub: 事件类型未注册（Scheme.eventTypes 闸门）")
	// ErrLevel level 不在 log 式等级词汇表（debug/info/warn/error/fatal，rule 1b）。
	ErrLevel = errors.New("eventpub: level 不在词汇表（debug/info/warn/error/fatal）")
	// ErrDenied 发布权限域拒绝（publish × events；与 apply 写权限域分立——
	// 对象 write 不产生发布权，发布权不产生对象 write）。
	ErrDenied = errors.New("eventpub: 发布权限拒绝（动作=publish × 域=events）")
	// ErrScope 显式声明的 scope 越出四层词汇（BUG-010，event.md 规则 19——事件必带
	// 精确四层词 builtin|global|systems/<s>|systems/<s>/instances/<i>，野 scope 拒绝；
	// 缺席不是错误——走 involved 派生回填）。
	ErrScope = errors.New("eventpub: scope 不在四层词汇（builtin|global|systems/<s>|systems/<s>/instances/<i>）")
	// ErrSource 内部可信发布的来源词形越表（workservice #30 来源语义修正——机器通路只用
	// agent/connector/system，human 恒由注入通道 Publish 判定，不接受内部声明）。
	ErrSource = errors.New("eventpub: source 越出来源词汇或不可内部声明（agent|connector|system）")
)

// 来源词汇（event.md 规则 8 三分类 + workservice #30 语义修正）：
//   - human：真人经注入通道（POST /v1/events）注入——只由 Publish 服务侧判定；
//   - agent/connector/system：引擎/内置 agent、connector watch 桥、系统自产——
//     进程内装配面经 PublishAs 声明，绝不经 HTTP 载荷（防来源伪造）。
const (
	SourceHuman     = "human"
	SourceAgent     = "agent"
	SourceConnector = "connector"
	SourceSystem    = "system"
)

// SourceVocabulary 内部可信发布可声明的来源集合（human 不在其中——防机器通路冒认真人）。
var SourceVocabulary = map[string]bool{SourceAgent: true, SourceConnector: true, SourceSystem: true}

// ValidSource 来源词形是否合法（审计面消费同一词汇，零双源）。
func ValidSource(s string) bool { return SourceVocabulary[s] }

// LevelVocabulary log 式等级词汇表（event.md rule 1b；与 eventbus 归一化口径一致——
// 发布面在入总线前显式校验，拒绝越词值而不是静默归一）。
var LevelVocabulary = map[string]bool{"debug": true, "info": true, "warn": true, "error": true, "fatal": true}

// Request 一次注入请求（HTTP 载荷投影；Source 不在此——来源是服务侧判定）。
type Request struct {
	Type     string // 必填：Scheme.eventTypes 之一
	Involved string // involvedRef 投影 kind/scope/name（可缺省：路由按类型照走，owner 解析为空）
	Level    string // 可缺省：空=注册表 defaultLevel 投影；越词=拒绝
	DedupKey string // 可缺省：空=ID（永不聚合，eventbus 既有口径）
	Scope    string // 可缺省：metadata.scope 四层词显式声明（BUG-010，event.md 规则 19）；
	// 空=按 involved 所属 scope 服务侧推导回填（FromInvolved——派生不出合法词=兜底 global）；
	// 显式给出但越出四层词汇=拒绝（ErrScope，400）
	Run int64 // 可缺省：审批信号目标 run 序号（0=按锚最新挂起 run；>0=定向 run——console 批闸行携带）
	// Decision 判断词（可缺省——2026-11-28 workflow 分叉裁决：完成回执携带的分叉边词；
	// 零校验透传到 Event.Decision，词合法性=目标 workflow 迁移表在 resume 时判定）
	Decision string
	// #217 结构化改动账（可缺省——session_writeback 回整三词：filesTouched[]/verdict/
	// lessons[] 随完成信号透传 Event 同名键，装配层桥转交回写触发点落账；零校验透传）。
	FilesTouched []string
	Verdict      string
	Lessons      []string
	// #276 人工介入留痕（审批主体/代批委托方/审批理由或 escalation 答复内容）。
	Actor       string
	Note        string
	DelegatedBy string
	// #331 service 会话完成回执 transcript 引用/正文（随 ServiceSessionCompleted 透传）。
	SessionID      string
	TranscriptPath string
	Transcript     string
}

// Publisher 事件发布面引擎（进程内单例，cored 装配；测试零值注入假总线）。
// Perm 缺省=零值权限系统（空授权面 fail-closed，仅 DefaultAdmin 字面量兜底）——
// 装配层在 --allow-apply 权限对象装载后注入同一 *permission.System（与 apply 写面
// 同一代权威快照，判定依据可追）。
type Publisher struct {
	Sch  *scheme.Scheme
	Bus  *eventbus.Bus
	Perm *permission.System
	// Semantic 可选语义去重总线（#88 Escalate 风暴）：非 nil 时 Escalate 类事件走
	// PublishStable 的稳定键归一（时间戳降级为附带字段），同因窗口内合并不新增行；
	// nil=零翻转（旧调用方零行为变化）。只有 Escalate 走此通道——其它类型口径不变。
	Semantic *eventbus.SemanticBus
}

// Publish 注入一条事件：类型注册校验 → 主体发布权判定 → level 投影/校验 → 总线发布
// （同主干：窗口去重、订阅派发、event_log 归档全在 eventbus.Publish 内）。
// 返回规范化后的事件（ID/At/Level/DedupKey 就地归一）——回执与留痕 eventId 同源。
// 窗口内同 DedupKey 聚合返回原事件但不再投递不归档（eventbus 聚合语义，调用方可比对此前回执）。
func (p *Publisher) Publish(req Request, sub *permission.Subject) (*eventbus.Event, error) {
	if req.Type == "" {
		return nil, ErrNoType
	}
	et, err := p.Sch.LookupEventType(req.Type)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotRegistered, err)
	}
	// 发布权限域判定（ByRole：请求级主体 role 表查表——permission.md §4 b 路；
	// 判定留痕=event_log source=human + 权限审计随调用方 ops 面）。
	sys := p.Perm
	if sys == nil {
		sys = &permission.System{} // 空授权面 fail-closed（宁拒不降级）
	}
	if err := sys.Check(*sub, PublishDomain, PublishAction, permission.ByRole); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDenied, err)
	}
	if req.Actor == "" && sub != nil {
		req.Actor = sub.ID()
	}
	return p.emit(req, et, SourceHuman)
}

// PublishAs 进程内可信发布（workservice #30 来源语义修正）：source 由服务侧装配面显式判定
// （agent/connector/system），不经注入通道的发布权判定——HTTP 注入面仍走 Publish 恒 human，
// 机器通路事件（自审批判决/connector watch/系统自产）由此与真人注入可审计区分。human 词形
// 不接受内部声明（防机器通路冒认真人）；类型注册/level 缺省投影/scope/总线归档与 Publish 同管线。
func (p *Publisher) PublishAs(req Request, source string) (*eventbus.Event, error) {
	if !ValidSource(source) {
		return nil, fmt.Errorf("%w: %q", ErrSource, source)
	}
	if req.Type == "" {
		return nil, ErrNoType
	}
	et, err := lookupInternalEventType(p.Sch, req.Type)
	if err != nil {
		return nil, err
	}
	return p.emit(req, et, source)
}

// PublishCodeDiffReport 经典文档更新链判断面触发事件（#451 docwatch 桥；source 恒 engine
// ——scheme CodeDiffReport 行同源，进程内可信发布 PublishAs 同管线零旁路）。ok=false=
// 类型未注册/总线拒绝（调用方如实关断词形，不装成功）。
func (p *Publisher) PublishCodeDiffReport(docAnchor, note string) (string, bool) {
	if p == nil {
		return "", false
	}
	ev, err := p.PublishAs(Request{
		Type:     "CodeDiffReport",
		Involved: docAnchor,
		DedupKey: fmt.Sprintf("codediff:%s:%d", docAnchor, time.Now().Unix()),
		Note:     note,
	}, "engine")
	if err != nil {
		return "", false
	}
	return ev.ID, true
}

// emit 类型注册已前置的最终发布段（Publish/PublishAs 共用：level 投影+scope 校验+事件构造+
// 总线发布，零旁路）；source 已由调用面判定，本段不再改写——回执与归档同源。
func (p *Publisher) emit(req Request, et *scheme.EventType, source string) (*eventbus.Event, error) {
	level := req.Level
	if level == "" {
		level = et.DefaultLevel // 注册表缺省投影（Escalate→error 等权威分诊口径）
	}
	if !LevelVocabulary[level] {
		return nil, fmt.Errorf("%w: %q", ErrLevel, level)
	}
	// metadata.scope（BUG-010，event.md 规则 19①）：显式声明先校验四层词汇（越词=拒绝
	// 不静默归一）；缺席=服务侧按 involved 所属 scope 推导回填（总线 Publish 内同口径兜底，
	// 这里先定形使回执 scope 与归档行一致——回执可回指）。
	if req.Scope != "" && !eventscope.Valid(req.Scope) {
		return nil, fmt.Errorf("%w: %q", ErrScope, req.Scope)
	}
	e := &eventbus.Event{
		Type: req.Type, Source: source, Involved: req.Involved,
		Level: level, DedupKey: req.DedupKey,
		Scope: req.Scope, Run: req.Run, Decision: req.Decision,
		FilesTouched: req.FilesTouched, Verdict: req.Verdict, Lessons: req.Lessons, // #217 改动账透传
		Actor: req.Actor, Note: req.Note, DelegatedBy: req.DelegatedBy, // #276 人工介入主体/正文透传
		SessionID: req.SessionID, TranscriptPath: req.TranscriptPath, Transcript: req.Transcript, // #331 会话 transcript 引用/正文透传
	}
	if e.Scope == "" {
		e.Scope = eventscope.FromInvolved(e.Involved)
	}
	// #88：Escalate 类事件接可选语义总线（稳定键 dedup，时间戳降级附带字段）。
	// 仅 Escalate + Semantic 非 nil 时走；reason 从原始 dedupKey 的语义前缀抽取，
	// 无键时按 involved 稳定派生（绝不从时间戳造键）。失败=退回原总线 Publish（不吞事件）。
	if e.Type == "Escalate" && p.Semantic != nil {
		reason := eventbus.StableReasonOf(e.DedupKey, "")
		if _, serr := p.Semantic.Publish(e, reason); serr == nil {
			return e, nil
		}
		// 语义通道拒绝=诚实降级到原总线（e.DedupKey 可能被归一，已是稳定键则复用）。
	}
	if err := p.Bus.Publish(e); err != nil {
		return nil, err // ErrRejected（缺 type 已前置拦截，防御性透传）
	}
	return e, nil
}

// 发布权限域词汇（event.md 规则 8：动作=publish × 域=events 资源域——
// permission.Role.Holds 资源域形态精确比对）。
const (
	PublishDomain = "events"
	PublishAction = "publish"
)
