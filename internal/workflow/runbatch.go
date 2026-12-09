// runbatch.go —— 「每 10 条 run 终态发一次」批量事件触发面（2026-12-05 用户令「参考
// daily-page-audit 创造一个 workflow-session-analysis……触发条件是 10 条 run 结束」）。
//
// 判定面（RunLog 进程内扫描，与熔断扫描 circuitSweepLocked 同点调用、调用方持 r.mu——
// advance.go Advance 收口处）：run 状态词上拍对照捕捉「非终态→终态」迁移，终态=
// converged ∨ failed（cancelled/rejected 语义落 failed 词形天然计入）；只计进程内迁移
// （受理即败/启动恢复历史行首见不计——与熔断扫描首见登记不计数同口径）；跨 RunBatchSize
// 的倍数收集 RunBatchNote（锁内收集、锁外回调 RunOptions.OnRunBatch——装配层发布
// RunBatchDone）。nil 钩子=零扫描零翻转（可选能力缺席既有行为面零变化）。
package workflow

// RunBatchSize 批量事件触发步长（用户令原文「10 条 run 结束」——终态计数的报数倍数）。
const RunBatchSize = 10

// RunBatchNote 一次满 10 条终态的上报词形（OnRunBatch 钩子载荷——装配层转 RunBatchDone）。
type RunBatchNote struct {
	TerminalCount int64     // 进程内累计终态 run 数（本批恰为 RunBatchSize 的倍数）
	LastRun       RunRecord // 本批最后一条落终态的 run（involved/锚词投影出处）
}

// runBatchSweepLocked 每拍全环扫描（调用方持 r.mu——Advance 收口处、circuitSweepLocked
// 同点调用）：与上拍观测的状态词对照，捕捉 converged/failed 终态迁移；跨 RunBatchSize
// 倍数收集上报词形。首见（!seen）不计——受理即败/启动恢复的历史终态行不冒充本进程迁移；
// 钩子缺席（OnRunBatch=nil）直接返回——零扫描零翻转。
func (r *RunLog) runBatchSweepLocked(q *[]RunBatchNote) {
	if r.opts.OnRunBatch == nil {
		return // nil 钩子=零扫描零翻转（装配层未挂批量事件面）
	}
	for i := range r.ring {
		run := &r.ring[i]
		cur := string(run.Status)
		prev, seen := r.runBatchSeen[run.Run]
		r.runBatchSeen[run.Run] = cur
		if !seen || prev == cur {
			continue // 首见登记不计数（历史行/受理即败）；未迁移跳过
		}
		switch cur {
		case RunConverged, RunFailed: // 终态词形二值——cancelled/rejected 语义落 failed 天然计入
			r.runBatchTerminals++
			if r.runBatchTerminals%RunBatchSize == 0 {
				*q = append(*q, RunBatchNote{TerminalCount: r.runBatchTerminals, LastRun: *run})
			}
		}
	}
}
