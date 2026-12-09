// judge_read.go —— batch-judge-regression：judge 判据读面的有界快照读单点。
//
// prod 实证（2026-12-09 run 30341/30455，/tmp/approvaldiff.log 取证）：judge 拍在
// runs 投影读（State()——RunLog.mu 无界 Lock）上无限期等锁，handling-statuses 段
// 37min 无 done 无 fail trace，goroutine 活到进程重启才消失；而 run 面只看到
// inner-spawn 后静默（err 永不回执）。本文件给全部 judge 判据读面统一有界读入口：
// 实现侧（RunLog）支持 StateBounded 时锁预算内拿不到=诚实降级空快照（判据缺席，
// 不冒充已查）；未实现=既有无界读零翻转。
package approvaldiff

import (
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// boundedStateReader 有界快照读面（workflow.RunLog 实现；测试替身可不实现=零翻转）。
type boundedStateReader interface {
	StateBounded(budget time.Duration) (workflow.RunState, bool)
}

// judgeReadBudget judge 判据读面的等锁预算（1s——锁滞留>1s 本拍判据缺席，下拍重试；
// 45s handling-status 预算不被等锁吃掉）。
const judgeReadBudget = time.Second

// runsStateBounded runs 投影有界读单点：实现 StateBounded=预算内读；拿不到=ok=false
// （调用方诚实降级）；未实现=既有 State() 零翻转。
func runsStateBounded(runs ChildRunReader) (workflow.RunState, bool) {
	if b, ok := runs.(boundedStateReader); ok {
		return b.StateBounded(judgeReadBudget)
	}
	return runs.State(), true
}

// runsBoundedOrEmpty 有界读的判据空快照形：拿不到锁=零运行快照（诚实缺席）。
func runsBoundedOrEmpty(runs ChildRunReader) workflow.RunState {
	st, ok := runsStateBounded(runs)
	if !ok {
		return workflow.RunState{}
	}
	return st
}
