// w6dedup_publish.go —— issue #88 发布面语义去重接线口（新文件，零改 publish.go）。
//
// PublishStable / PublishAsStable 与既有 Publish / PublishAs 同校验链（类型注册、发布权、
// level 缺省投影、scope 四层词），唯一差别是终点走 eventbus.SemanticBus：Escalate 的原始
// dedupKey（run 号+unix 秒）被换成 escalate:<type>:<involved>:<reason> 稳定键，时间戳降级
// 为事件附带字段；同因窗口内只回执不新增行，聚合账 Deduped 递增。
//
// 本批只加口面不替换旧调用点（文件互斥约束）——巡检/装配侧把 Escalate 发布切到这两个
// 入口即可生效；未接线的调用方零行为变化。
package eventpub

import (
	"errors"
	"fmt"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventscope"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// ErrNoSemanticBus 语义总线未装配（显式拒绝，不静默退回会刷屏的旧通路）。
var ErrNoSemanticBus = errors.New("eventpub: 语义去重总线未装配")

// StablePublishResult 语义发布回执（事件本体 + 聚合账结果，同源一份）。
type StablePublishResult struct {
	Event   *eventbus.Event
	Sem     *eventbus.SemanticResult
	Fresh   bool  // true=真放行（新行/新投递）；false=同因合并（零新增行）
	Deduped int64 // 该语义键累计合并数
}

// PublishStable 真人注入通道 + 语义去重（reason=稳定因由词，如 service-hang / fanout-hang；
// 空值时从原始 dedupKey 前缀抽取）。权限/来源语义与 Publish 完全一致（source 恒 human）。
func (p *Publisher) PublishStable(req Request, sub *permission.Subject, reason string, sb *eventbus.SemanticBus) (*StablePublishResult, error) {
	if req.Type == "" {
		return nil, ErrNoType
	}
	et, err := p.Sch.LookupEventType(req.Type)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotRegistered, err)
	}
	sys := p.Perm
	if sys == nil {
		sys = &permission.System{}
	}
	if err := sys.Check(*sub, PublishDomain, PublishAction, permission.ByRole); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDenied, err)
	}
	return p.emitStable(req, et, SourceHuman, reason, sb)
}

// PublishAsStable 进程内可信发布 + 语义去重（source=agent|connector|system 服务侧判定，
// human 不接受内部声明）；巡检/看门狗把 Escalate 切到此处即可根除时间戳键刷屏。
func (p *Publisher) PublishAsStable(req Request, source string, reason string, sb *eventbus.SemanticBus) (*StablePublishResult, error) {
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
	return p.emitStable(req, et, source, reason, sb)
}

// emitStable 与 emit 同校验口径的发布段，终点换成语义总线。校验重复是刻意的：publish.go
// 属其它批次互斥文件，本批只加新文件；两处校验词形保持逐字一致以防口径漂移。
func (p *Publisher) emitStable(req Request, et *scheme.EventType, source, reason string, sb *eventbus.SemanticBus) (*StablePublishResult, error) {
	if sb == nil {
		return nil, ErrNoSemanticBus
	}
	level := req.Level
	if level == "" {
		level = et.DefaultLevel
	}
	if !LevelVocabulary[level] {
		return nil, fmt.Errorf("%w: %q", ErrLevel, level)
	}
	if req.Scope != "" && !eventscope.Valid(req.Scope) {
		return nil, fmt.Errorf("%w: %q", ErrScope, req.Scope)
	}
	// 原始 dedupKey 先原样携带（含巡检时间戳），由语义总线归一并降级时间戳——
	// 回执里的 Event.DedupKey 已经是稳定键（总线就地改写，与归档同源）。
	e := &eventbus.Event{
		Type: req.Type, Source: source, Involved: req.Involved,
		Level: level, DedupKey: req.DedupKey,
		Scope: req.Scope, Run: req.Run, Decision: req.Decision,
	}
	if e.Scope == "" {
		e.Scope = eventscope.FromInvolved(e.Involved)
	}
	sem, err := sb.Publish(e, reason)
	if err != nil {
		return nil, err
	}
	return &StablePublishResult{Event: e, Sem: sem, Fresh: sem.Fresh, Deduped: sem.Deduped}, nil
}
