// approval_needed.go —— 引擎闸锚挂起的 ApprovalNeeded 自产事件装配（issue #168）。
//
// 缺口：run 落/重落 AwaitingApproval 挂起，引擎此前只改 run 投影不产事件——审批中心
// pendingItems 收不到该 run 的锚（#492 involved 无 issue 号、suspendWhy 空、owner=global
// 实际实证：事件流最近 12 条 ApprovalNeeded 全是 proposal 老事件，零条带 run 锚）。
// 修法：RunLog.OnApprovalNeeded 钩子（引擎锁内同轮收集、锁外回调）→ 本装配面走既有
// eventpub.PublishAs 主干发布（类型注册/level 缺省/scope/归档零旁路，event.md 规则 8）：
// type=ApprovalNeeded、involved=Workflow/<scope>/<name>、run=<runNo>（定向批闸一等锚）、
// dedup=approval-needed:<runNo>（事件账可对账；5s 同键窗口内重挂由引擎代次门控不重发）。
// 发布失败=非权威 stderr 可见，不翻转 run 迁移（挂起事实在 run 投影权威在案）。
package main

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventscope"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// approvalNeededHook 构造 RunOptions.OnApprovalNeeded 钩子（RunLog 锁外调用——不持 run 锁）。
func approvalNeededHook(bus *eventbus.Bus, sch *scheme.Scheme, logf func(string, ...any)) func(workflow.RunRecord) {
	return func(run workflow.RunRecord) {
		// involved 恒为 Workflow/<scope>/<name> 三段锚——绝不用 run.Involved（子流程 run 常为
		// Repository/<repo>#<N> 无锚形态，正是 #492 审批卡锚丢的根因）。scope 按 owner 当前
		// 取，越词/缺席兜底 global（与 approvalVerdictHook 同口径）。
		involved := approvalWorkflowRef(run)
		if bus == nil || sch == nil {
			return // 总线/注册表缺席=诚实不发布（缺口由 run 投影承载，不发明事件）
		}
		pub := &eventpub.Publisher{Sch: sch, Bus: bus}
		if _, err := pub.PublishAs(eventpub.Request{
			Type:     schemelib.EventTypeApprovalNeeded,
			Involved: involved,
			DedupKey: workflow.ApprovalNeededDedupKey(run.Run), // #400 键构造单点
			Run:      run.Run,                                  // 定向批闸一等锚（TargetRun>0——console 批闸行同形态）
		}, eventpub.SourceSystem); err != nil && logf != nil {
			logf("ApprovalNeeded 事件发布失败（非权威，挂起事实在 run 投影）: %v", err)
		}
	}
}

func approvalWorkflowRef(run workflow.RunRecord) string {
	scope := run.Owner
	if !eventscope.Valid(scope) {
		scope = "global"
	}
	return "Workflow/" + scope + "/" + run.Workflow
}
