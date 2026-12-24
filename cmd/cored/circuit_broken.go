// circuit_broken.go —— 熔断闸 Escalate 上报装配（T-ENG-01，workflow.md §9f）。
//
// RunLog.OnCircuitBroken 钩子（引擎锁内收集、锁外回调）→ eventpub.PublishAs 主干发布：
// type=Escalate、involved=Workflow/<scope>/<name>（CircuitBreakNote.Involved——绝不用 run
// 子流程形态）、level=warn、dedup=circuit-broken:<workflow>:<generation>（同代次引擎只回调
// 一次+事件账 dedup 双保险；复断=换代重报）。发布失败=非权威 stderr 可见，不翻转抑制语义
// （熔断事实在 run history circuit-broken 轨迹行+runs 查询面 circuitBroken 计数权威在案）。
package main

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventscope"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// circuitBrokenHook 构造 RunOptions.OnCircuitBroken 钩子（RunLog 锁外调用——不持 run 锁）。
func circuitBrokenHook(bus *eventbus.Bus, sch *scheme.Scheme, logf func(string, ...any)) func(workflow.CircuitBreakNote) {
	return func(note workflow.CircuitBreakNote) {
		scope := note.Scope
		if !eventscope.Valid(scope) {
			scope = "global" // 引擎锚名无 scope 段——involved 三段锚兜底 global（approvalNeededHook 同口径）
		}
		if bus == nil || sch == nil {
			return // 总线/注册表缺席=诚实不发布（缺口由 run 投影承载，不发明事件）
		}
		pub := &eventpub.Publisher{Sch: sch, Bus: bus}
		if _, err := pub.PublishAs(eventpub.Request{
			Type:     schemelib.EventTypeEscalate,
			Involved: "Workflow/" + scope + "/" + note.Workflow,
			Level:    "warn",
			DedupKey: note.DedupKey,
		}, eventpub.SourceSystem); err != nil && logf != nil {
			logf("熔断 Escalate 事件发布失败（非权威，熔断事实在 run 投影）: %v", err)
		}
	}
}
