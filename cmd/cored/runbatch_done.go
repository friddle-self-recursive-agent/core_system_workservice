// runbatch_done.go —— 「每 10 条 run 终态发一次」批量事件装配桥（2026-12-05 用户令
// 「参考 daily-page-audit 创造一个 workflow-session-analysis……触发条件是 10 条 run 结束」）。
//
// RunLog.OnRunBatch 钩子（引擎锁内收集、锁外回调）→ eventpub.PublishAs 主干发布：
// type=RunBatchDone、involved=Workflow/<scope>/<name>（scope 取 run.Owner，越词兜底
// global——circuit_broken.go 同口径）、dedup=run-batch:<n>（terminalCount 倍数——事件账
// 同批聚合防重复发）。发布失败=非权威 stderr 可见，不翻转计数（终态账面在 run 投影/runs
// 查询面权威在案，事件仅分析链可见性——workflow-session-analysis route 定向）。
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

// runBatchDoneHook 构造 RunOptions.OnRunBatch 钩子（RunLog 锁外调用——不持 run 锁）。
func runBatchDoneHook(bus *eventbus.Bus, sch *scheme.Scheme, logf func(string, ...any)) func(int64, workflow.RunRecord) {
	return func(terminalCount int64, lastRun workflow.RunRecord) {
		if bus == nil || sch == nil {
			return // 总线/注册表缺席=诚实不发布（缺口由 run 投影承载，不发明事件）
		}
		scope := lastRun.Owner // run.Owner 解析值=involved scope 段（用户令口径）
		if !eventscope.Valid(scope) {
			scope = "global" // 无效 scope 兜底 global（circuit_broken.go 同口径）
		}
		pub := &eventpub.Publisher{Sch: sch, Bus: bus}
		if _, err := pub.PublishAs(eventpub.Request{
			Type:     schemelib.EventTypeRunBatchDone,
			Involved: "Workflow/" + scope + "/" + lastRun.Workflow,
			Note:     "每 " + fmt.Sprint(workflow.RunBatchSize) + " 条 run 终态批量上报：进程内累计终态 " + fmt.Sprint(terminalCount) + " 条（终态形态 converged/failed——cancelled/rejected 落 failed 计入）",
			DedupKey: fmt.Sprintf("run-batch:%d", terminalCount),
		}, eventpub.SourceSystem); err != nil && logf != nil {
			logf("RunBatchDone 事件发布失败（非权威，终态账面在 run 投影）: %v", err)
		}
	}
}
