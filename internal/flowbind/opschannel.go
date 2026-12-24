// opschannel.go —— H5 工具调用前「回滚类型人审闸」（2026-11-26 用户裁决四文档同款：
// connector.md 规则 4 / workservice.md 规则 8 / task-scheme.md 规则 8 / agent.md 规则 3）。
//
// 判定（机械、fail-closed）：
//   - rollback.type=irreversible 或 undo:none → 每次调用前自产 ApprovalNeeded 并拦截，
//     人批（Grant）后才放行；失败后按 description 走事后补救，绝不尝试逆操作；
//   - 声明缺席/解析失败/枚举漂移（判不准）→ 同样缺省拦截（宁慢勿越，绝不把「读不出来」
//     当成「无需人审」）；声明在场且 type∈{code,agent,human} → 直接放行；
//   - 事件类型注册表闸门前置：ApprovalNeeded 未注册时不发布（仍拦截——审计事实不发明事件）。
//
// 边界：本件是「调用前闸」，不是执行器——WrapInvoke 把判定包在既有 invoke 函数外，
// 零新写路径零旁路；装配层（ops 桥/服务桥）把 WorkService 声明注册进来即可生效，
// 本文件不改任何既有文件。事件走 eventbus 既有主干（dedup/订阅/归档同面），
// 人批信号由 Grant(approvalID) 投影（装配层消费 ApprovalGranted/apply_log 判定行）。
package flowbind

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// 事件词（与 scheme.yaml eventTypes ApprovalNeeded 行同源；source=core=引擎自身判定产源）。
const (
	RollbackApprovalEventType   = schemelib.EventTypeApprovalNeeded
	RollbackApprovalEventSource = "core"
	RollbackApprovalLevel       = "warn"
)

// ErrRollbackApprovalRequired 调用被闸拦下（不可逆/声明缺席——调用方据此挂起，绝不执行）。
var ErrRollbackApprovalRequired = errors.New("flowbind: op 调用前须人审（rollback.type=irreversible / undo:none / 声明缺席）")

// ApprovalIDOf 一条待审键（同一 connector/op 的调用窗口聚合：与 ApprovalNeeded.dedupKey 同源）。
func ApprovalIDOf(connector, op string) string {
	return "rollback:" + strings.TrimSpace(connector) + ":" + strings.TrimSpace(op)
}

// EventSink 事件出站口（*eventbus.Bus 满足；nil=只判定不投递——headless/旧装配零事件面）。
type EventSink interface {
	Publish(*eventbus.Event) error
}

// GateOptions 调用前闸可调项（零值可用：无注册表=全拦截，无 scheme=跳过类型注册闸）。
type GateOptions struct {
	// Resolve WorkService 回滚声明解析器（可选）；返回 error 或缺席=缺省拦截。
	Resolve func(connector, op string) (repository.ToolRollbackDecl, bool)
	// Scheme 类型注册表（可选）：非 nil 时 ApprovalNeeded 未注册即不发布（仍拦截）。
	Scheme *scheme.Scheme
	// Sink 事件出站口（可选）。
	Sink EventSink
	// Scope ConnectorOps 对象的 scope（缺省 global——involvedRef 三段形态）。
	Scope string
}

// GateDecision 一次调用前判定（机读投影，装配层可查询审计）。
type GateDecision struct {
	Connector    string                      `json:"connector"`
	Op           string                      `json:"op"`
	Allowed      bool                        `json:"allowed"`
	NeedApproval bool                        `json:"needApproval"`
	Granted      bool                        `json:"granted"`
	Reason       string                      `json:"reason"`
	ApprovalID   string                      `json:"approvalId,omitempty"`
	Decl         repository.ToolRollbackDecl `json:"decl"`
	At           time.Time                   `json:"at"`
}

// GateState 判定环快照（旧→新；cap 截断后 accepted 计数不丢）。
type GateState struct {
	Accepted  int64          `json:"accepted"`
	Decisions []GateDecision `json:"decisions"`
}

// RollbackGate 调用前闸。
type RollbackGate struct {
	opts    GateOptions
	mu      sync.Mutex
	grants  map[string]bool
	state   GateState
	capHint int
}

// NewRollbackGate 构建调用前闸（cap<=0=缺省 256）。
func NewRollbackGate(opts *GateOptions) *RollbackGate {
	g := &RollbackGate{grants: map[string]bool{}, capHint: 256}
	if opts != nil {
		g.opts = *opts
	}
	return g
}

// Grant 人批信号投影（approvalID=ApprovalIDOf；重复幂等）。装配层消费
// ApprovalGranted / apply_log 判定行后调用；未调用即持续拦截。
func (g *RollbackGate) Grant(approvalID string) bool {
	if g == nil || strings.TrimSpace(approvalID) == "" {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.grants[approvalID] = true
	return true
}

// Revoke 撤回批准（幂等；审批驳回/对象变更后复位——下一次调用重新拦截）。
func (g *RollbackGate) Revoke(approvalID string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.grants, approvalID)
}

// State 判定快照（拷贝返回，旧→新）。
func (g *RollbackGate) State() GateState {
	if g == nil {
		return GateState{}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	rows := make([]GateDecision, len(g.state.Decisions))
	copy(rows, g.state.Decisions)
	return GateState{Accepted: g.state.Accepted, Decisions: rows}
}

// BeforeInvoke 调用前判定（decl 显式优先；nil 走 opts.Resolve）。
// 返回 decision.Authoritative：Allowed=false 时调用方必须挂起，不得执行 invoke。
func (g *RollbackGate) BeforeInvoke(connector, op string, decl *repository.ToolRollbackDecl) (GateDecision, error) {
	if g == nil {
		return GateDecision{Connector: connector, Op: op, Allowed: true, Reason: "闸缺席（nil=不适用）"}, nil
	}
	d := repository.ToolRollbackDecl{}
	if decl != nil {
		d = *decl
	} else if g.opts.Resolve != nil {
		if got, ok := g.opts.Resolve(connector, op); ok {
			d = got
		}
	}
	gate := needsApproval(d)
	dec := GateDecision{
		Connector: connector, Op: op, Decl: d, At: time.Now(),
		Allowed: !gate, NeedApproval: gate,
	}
	if !gate {
		dec.Reason = "rollback 声明在场且类型可机读（code|agent|human）——按声明执行"
		return g.record(dec), nil
	}
	dec.ApprovalID = ApprovalIDOf(connector, op)
	if gateReason(d) != "" {
		dec.Reason = gateReason(d)
	} else {
		dec.Reason = "rollback 声明缺席/不可判（缺省拦截）"
	}
	g.mu.Lock()
	if g.grants[dec.ApprovalID] {
		dec.Granted = true
		dec.Allowed = true
	}
	g.mu.Unlock()
	if !dec.Allowed {
		g.publish(dec)
		return g.record(dec), ErrRollbackApprovalRequired
	}
	dec.Reason += "（已人批放行）"
	return g.record(dec), nil
}

// WrapInvoke 把闸包在既有 invoke 外（零新传输/零新执行器：invoke 仍是原来的 op 调用）。
func (g *RollbackGate) WrapInvoke(ctx context.Context, connector, op string, decl *repository.ToolRollbackDecl, invoke func(context.Context) ([]byte, error)) ([]byte, error) {
	dec, err := g.BeforeInvoke(connector, op, decl)
	if err != nil || !dec.Allowed {
		return nil, ErrRollbackApprovalRequired
	}
	if invoke == nil {
		return nil, fmt.Errorf("flowbind: op %s/%s 调用体缺席", connector, op)
	}
	return invoke(ctx)
}

// needsApproval 不可逆/undo:none/声明缺席或类型漂移 → 每次调用人审（fail-closed）。
func needsApproval(d repository.ToolRollbackDecl) bool {
	if d.Undo == "none" || d.Type == schemelib.RollbackTypeIrreversible {
		return true
	}
	if !d.Present {
		return true // 缺省拦截：无声明不可判，绝不默认放行
	}
	switch d.Type {
	case schemelib.RollbackTypeCode, schemelib.RollbackTypeAgent, schemelib.RollbackTypeHuman:
		return false
	default:
		return true // 空/未知类型=声明漂移，缺省拦截
	}
}

// gateReason 拦截原因（人读+审计；先写清不可逆，再写声明缺席/漂移）。
func gateReason(d repository.ToolRollbackDecl) string {
	switch {
	case d.Undo == "none":
		return "undo:none（根本无法回滚）——每次调用前须人审，失败按 description 事后补救"
	case d.Type == schemelib.RollbackTypeIrreversible:
		return "rollback.type=irreversible（外发/不可撤回动作）——每次调用前须人审"
	case !d.Present:
		return "rollback 声明缺席（缺省拦截——先补声明再放行）"
	default:
		return fmt.Sprintf("rollback.type=%q 不在 code|agent|human|irreversible（声明漂移，缺省拦截）", d.Type)
	}
}

// publish ApprovalNeeded 自产（类型注册闸门前置：未注册不发布但照拦）。
func (g *RollbackGate) publish(dec GateDecision) {
	if g.opts.Sink == nil {
		return
	}
	if g.opts.Scheme != nil {
		if _, err := g.opts.Scheme.LookupEventType(RollbackApprovalEventType); err != nil {
			return // 注册表唯一开关：未注册不发布（事件不发明）
		}
	}
	scope := strings.TrimSpace(g.opts.Scope)
	if scope == "" {
		scope = "global"
	}
	evt := &eventbus.Event{
		Type:     RollbackApprovalEventType,
		Source:   RollbackApprovalEventSource,
		Involved: "ConnectorOps/" + scope + "/" + dec.Connector,
		DedupKey: dec.ApprovalID,
		Level:    RollbackApprovalLevel,
	}
	_ = g.opts.Sink.Publish(evt) // 事件是通知不是判定：投递失败不改变拦截结论
}

// record 判定入环（cap 截断丢最旧，accepted 计数不丢）。
func (g *RollbackGate) record(dec GateDecision) GateDecision {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.state.Accepted++
	if len(g.state.Decisions)+1 > g.capHint {
		g.state.Decisions = g.state.Decisions[1:]
	}
	g.state.Decisions = append(g.state.Decisions, dec)
	return dec
}
