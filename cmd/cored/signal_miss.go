// signal_miss.go —— 审批信号零作用上报钩子（issue #65）：run 域审批信号匹配失败时
// 回执一条 warn 事件（dedup=eventId）+ stderr 告警，缺口可见不静默（R-ENG 可用性准则）。
// 批准不再静默丢失挂到 6h 审批超时闸被误判为「人未批」。
package main

import (
	"fmt"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// signalMissedEventType 承载零作用回执的已注册事件类型。Scheme.eventTypes 权威声明在
// core_design 仓（跨仓面不在本 issue 最小改动面内），复用恒注册的 Escalate 类型并显式
// level=warn；DedupKey=原事件 ID，保证同一条丢失批准只回执一次。
const signalMissedEventType = schemelib.EventTypeEscalate

// signalMissHook 构造 OnSignalMissed 钩子（RunLog 锁外调用——不持 run 锁）。
// 两项均 best-effort——审计非权威，失败 stderr 可见，不翻转已完成的 run 迁移。
func signalMissHook(bus *eventbus.Bus, sch *scheme.Scheme, logf func(string, ...any)) func(workflow.TriggerRecord, string) {
	return func(rec workflow.TriggerRecord, reason string) {
		msg := fmt.Sprintf("审批信号零作用（%s）：type=%s targetRun=%d involved=%q eventId=%s",
			reason, rec.Type, rec.TargetRun, rec.Involved, rec.EventID)
		if logf != nil {
			logf("%s", msg)
		}
		if bus == nil || sch == nil {
			return // 总线/注册面缺席=只留 stderr，缺口仍可见
		}
		pub := &eventpub.Publisher{Sch: sch, Bus: bus}
		if _, err := pub.PublishAs(eventpub.Request{
			Type: signalMissedEventType, Involved: rec.Involved,
			Level: "warn", DedupKey: rec.EventID,
		}, eventpub.SourceSystem); err != nil {
			if logf != nil {
				logf("审批信号零作用 warn 回执发布失败（非权威，审计缺口可见）: %v", err)
			}
		}
	}
}
