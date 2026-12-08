// deliveryhook.go —— 交付落地事件钩（issue #367 修法方向②「push→merge→close 同拍完成」
// 的引擎半边）。
//
// #364/#367 实证：fix 链 converged 后要等下一次 repo-push 批次（周期性 ~1h 级），push 后
// 再等合并拍、再等关闭判定拍——三段串行等待吃掉交付生命周期一半以上；开发本身只占 10-15%。
// 缺口根因：push 落地事实（桥侧 repoPushBatch 逐支核对 origin 写穿透 SetDeliveryStatus）
// 产生在**装配层桥**，引擎侧没有任何信号面——下游动作（子链回执上行/发版批次点火）只能
// 等既有周期拍，事实到得再快链路也按节拍走。
//
// 本节把「本批交付已落地 origin」从桥侧回调回引擎：SetDeliveryStatus 写入 DeliveryPushed
// 且 run 为父链（ParentRun=0 ∧ 有子链）时，同拍回调 OnDeliveryPushed（锁内收集锁外派发，
// 与 OnRunBatch 同范式）+ 幂等留痕行（on=delivery-pushed，同 run 只落一次）。
// nil 钩子=纯写穿透既有行为面零翻转（可选能力缺席）。
//
// 装配层消费（cmd/cored）：①子链 FanoutSignal 上行（父 run 的 repo-push 立即执行——不再
// 等 join 补扫/下一拍推进拍）；②RunBatchDone 事件（既有事件路，交付完成即时可观测；
// dedup 尾段 commit 防风暴）。close 对账已由桥侧同拍执行（closeLandedAfterPush 在
// repoPushBatch 回执段），本面不重复——单一事实源（桥侧既有判据 #360 DeployEvidence360）。
package workflow

import "time"

// EdgeDeliveryPushed 交付落地留痕行词（history on——幂等锚：同 run 只落一次，
// 重置/重复回调不再留痕不重入）。
const EdgeDeliveryPushed = "delivery-pushed"

// DeliveryJoinNudge 交付落地即拍的 join 催拍（issue #367 修法方向②——#364 实证
// converged→push 段 50-90min 全耗在「等下一次 repo-push 批次/等下一拍推进」的定期节拍；
// push 落地事实（桥侧 SetDeliveryStatus(pushed)）已到，父 run 若仍挂 fanout join 就不再
// 等下一拍补扫：用环内子 run 现势复核 join 判据（fanoutJoinBackstopLocked 同款），join
// 满足即沿声明表 fanout-complete 边续行并同拍派发落点（repo-push 节点即刻执行）。
//
// 边界（零翻转）：父 run 不在 fanout 挂起（已续行/终态/其它挂起）=零作用；join 判据不满
// 足（仍有子 run 在途）=零作用（不冒充汇聚——既有 join 权威不变）；幂等（重复催拍零重复
// 迁移）。返回 true=本拍完成 join 续行。
func (r *RunLog) DeliveryJoinNudge(parentRun int64) bool {
	if r == nil || parentRun <= 0 {
		return false
	}
	var sp *spawnReq
	joined := false
	r.mu.Lock()
	idx := r.indexOfRunLocked(parentRun)
	if idx >= 0 && r.ring[idx].Status == RunSuspended && r.ring[idx].SuspendWhy == SuspendFanout {
		if r.fanoutJoinBackstopLocked(&r.ring[idx]) {
			joined = true
			if r.opts.Store != nil {
				persistAppend("run 扇出汇聚（交付落地即拍）", r.opts.Store.AppendRun(runToRow(r.ring[idx])))
			}
			next := r.ring[idx].Phase
			// 落点=执行单元节点时同一挂起-派发落面（与 Advance 落点语义同源——repo-push
			// 节点即刻派发，不等下一拍推进器）；普通相位落点返回 nil（已由 backstop 续行）。
			sp = r.landAfterAdvanceLocked(&r.ring[idx], next)
		}
	}
	r.mu.Unlock()
	if sp != nil {
		r.dispatchSpawnReq(*sp) // 锁外派发（非阻塞契约——与 Advance 出锁派发同款）
	}
	return joined
}

// MutateForTest 投影面测试辅助（跨包锚测用）：fn 在引擎锁内执行——调用方可改
// SubRuns 状态词/挂起因由等投影字段构造判定现场。**生产代码禁用**（只供锚测构造
// fanout 挂起/信号丢失窗口等引擎落点语义现场）；词形越轨由调用方自负。
func (r *RunLog) MutateForTest(runID int64, fn func(run *RunRecord)) bool {
	if r == nil || runID <= 0 || fn == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		return false
	}
	fn(&r.ring[idx])
	return true
}

// deliveryPushedSweepLocked push 落地扫描（调用方持 r.mu——SetDeliveryStatus 写穿透点
// 调用）：逐 run 对照上拍 deliveryStatus，捕捉 "→pushed" 迁移；父链命中即收集上报词形
// 并留痕。首见登记不计数（恢复装载的历史 pushed 不冒充本进程事实——runbatch.go 同口径：
// NewRunLog 恢复路径 pre-seen 全环状态，写穿透只捕捉本进程桥侧真事实）。
func (r *RunLog) deliveryPushedSweepLocked(q *[]RunRecord) {
	if r.opts.OnDeliveryPushed == nil {
		return // nil 钩子=零扫描零翻转（装配层未挂交付事件面）
	}
	for i := range r.ring {
		run := &r.ring[i]
		if run.DeliveryStatus != DeliveryPushed {
			continue // 非 pushed 不置位（sticky——同 run 只上报一次，防状态抖动重放）
		}
		seen := r.deliverySeen[run.Run]
		r.deliverySeen[run.Run] = true
		if seen {
			continue // 已上报过=幂等去重（重复回调零重复派发）
		}
		if run.ParentRun != 0 || len(run.SubRuns) == 0 {
			continue // 子链/无子链 run 的落地=投影面事实，无链路收口语义
		}
		// 幂等留痕行（history on=delivery-pushed——run 卡/事件流可回指；同 run 一次）。
		dup := false
		for _, h := range run.History {
			if h.On == EdgeDeliveryPushed {
				dup = true
				break
			}
		}
		if !dup {
			run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase,
				On: EdgeDeliveryPushed, At: stampNano(time.Now()),
				Note: "本批交付已落地 origin（deliveryStatus=pushed，#367 push→merge→close 同拍收口——子链上行+批次点火即拍）"})
		}
		*q = append(*q, *run)
	}
}
