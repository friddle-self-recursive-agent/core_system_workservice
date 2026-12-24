// delivery_pushed.go —— 交付落地即记装配桥（issue #367 修法方向②「converged 即刻触发
// push／push→merge→close 同轮完成」的事件半边）。
//
// RunLog.OnDeliveryPushed（引擎锁外回调——repo-push 桥核对 origin 落地写穿透 pushed 时
// 同轮触发）消费两路：
//
//	① 子流程 FanoutSignal 上行：父 run 仍挂 SuspendFanout（join 判据满足但汇聚轮未到/
//	   汇聚后续行尚未把父 run 推进到 repo-push 相位）时，显式信号一次——引擎
//	   fanoutCompleteLocked 按声明表 fanout-complete 边续行（幂等：父已续行=零作用）。
//	   effect：converged→push 段从「等下一轮推进/批次节拍」收敛为「落地即记」。
//	② RunBatchDone 事件：既有事件路（runbatch_done.go 同形态），involved=Workflow 锚、
//	   dedup=delivery-pushed:<run>（防重复放风暴）；发布失败=stderr 注记非权威——事实在
//	   run 投影（deliveryStatus/history delivery-pushed 行）已留痕。
//
// 边界：桥/总线/注册表缺席=诚实不发布不派发（缺口由 run 投影承载）；回调恒非阻塞
// （FanoutSignal 进程内同步但引擎侧非阻塞契约；HTTP 面零新增）。
package main

import (
	"fmt"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventscope"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// deliveryPushedHook 构造 RunOptions.OnDeliveryPushed 钩子（RunLog 锁外调用——不持 run 锁）。
// runs 须经指针后置注入（构造序：runOpts 早于 NewRunLog——与其它桥解环同款）。
func deliveryPushedHook(bus *eventbus.Bus, sch *scheme.Scheme, bridgePtr **opsRunBridge, logf func(string, ...any)) func(workflow.RunRecord) {
	return func(run workflow.RunRecord) {
		log := logf
		if log == nil {
			log = func(string, ...any) {}
		}
		// ① 子流程上行：父 run 仍挂 fanout join 时显式催轮（幂等——join 判据不满足/父已
		//    续行/终态=零作用；join 满足即沿声明表 fanout-complete 边续行并同轮派发落点，
		//    repo-push 节点即刻执行不等下一轮）。
		if bridge := *bridgePtr; bridge != nil && bridge.runs != nil && run.Run > 0 {
			if ok := bridge.runs.DeliveryJoinNudge(run.Run); ok {
				log("delivery-pushed 上行：父 run %d join 催轮命中（#367 落地即记——repo-push 不等下一轮）", run.Run)
			}
		}
		// ② 交付完成事件（既有 RunBatchDone 形态——分析链/事件流即时可见）。
		if bus == nil || sch == nil {
			return // 总线/注册表缺席=诚实不发布（缺口由 run 投影承载，不发明事件）
		}
		scope := run.Owner
		if !eventscope.Valid(scope) {
			scope = "global"
		}
		involved := "Workflow/" + scope + "/" + run.Workflow
		if involved == "Workflow/global/" || run.Workflow == "" {
			involved = run.Involved // 非批式锚兜底 involved 原词（不拼空锚）
		}
		pub := &eventpub.Publisher{Sch: sch, Bus: bus}
		if _, err := pub.PublishAs(eventpub.Request{
			Type:     schemelib.EventTypeRunBatchDone,
			Involved: involved,
			Note:     "交付落地即记（#367）：本批修复已并入并落地 origin（deliveryStatus=pushed）——push→merge→close 同轮收口，子流程上行+批次点火不再等批次节拍",
			DedupKey: fmt.Sprintf("delivery-pushed:%d", run.Run),
		}, eventpub.SourceSystem); err != nil {
			log("delivery-pushed 事件发布失败（非权威，事实在 run 投影 deliveryStatus/history）: %v", err)
		}
	}
}
