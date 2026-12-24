// approval_needed.go —— AwaitingApproval 挂起的人注意事件上报（issue #168）。
//
// 根因：run 落闸锚挂起只改 run 投影（phase/status），没有任何 clamp 同轮产 ApprovalNeeded
// 事件——审批中心 pendingItems 只从事件归档行/草稿/proposal 取卡，run 锚（尤其 involved
// 无 issue 号、suspendWhy=inner-agent、owner=global）在审批屏找不到卡，用户点「去审批」
// 只能落到同锚旧 run。本文件把「挂起」与「人注意事件」收口到同一拍：引擎锁内扫面收集
// 新挂起代次，锁外回调装配层发布（类型/level/dedup 仍走既有 eventpub 主干）。
//
// 代次口径：同一挂起代次只上报一次（Advance 每轮都会扫面，不重复发事件）；批准/驳回/
// 超时/再次触发离开闸锚即清代次，重挂=新代次重新上报——旧判决不挡新审批。钩子缺席=
// 零翻转（纯内存引擎/单测既有行为面不变）。
package workflow

import "time"

// collectApprovalNeededLocked 锁内扫描环内 run，收集**当前代次尚未上报**的闸锚挂起 run。
// 调用方持 r.mu；非闸锚挂起/已续行/终态的 run 清掉上报标记（为下一轮挂起让路）。
func (r *RunLog) collectApprovalNeededLocked(out *[]RunRecord) {
	if r.opts.OnApprovalNeeded == nil {
		return
	}
	if r.approvalNotified == nil {
		r.approvalNotified = map[int64]bool{}
	}
	for i := range r.ring {
		run := &r.ring[i]
		if run.operatorPaused {
			continue
		}
		if run.Status == RunSuspended && Phase(run.Phase) == AwaitingApproval {
			if !r.approvalNotified[run.Run] {
				r.approvalNotified[run.Run] = true
				*out = append(*out, *run)
			}
			continue
		}
		delete(r.approvalNotified, run.Run)
	}
}

// clearApprovalNeededLocked 显式清代次（闸锚离开的迁移落点调用——同一调用内离开又重挂
// 也能按新代次上报，不依赖下一轮扫面）。
func (r *RunLog) clearApprovalNeededLocked(runID int64) {
	delete(r.approvalNotified, runID)
}

// notifyApprovalNeeded 锁外上报（回调侧可走总线/HTTP 任意时长，绝不持 run 锁）。
func (r *RunLog) notifyApprovalNeeded(q []RunRecord) {
	if r.opts.OnApprovalNeeded == nil {
		return
	}
	for _, run := range q {
		r.opts.OnApprovalNeeded(run)
	}
}

// Rebuild the per-gate marker only from successful deliveries accepted
// during this stay at the gate. A failed send or an older approval must not
// silence a new request. Retry the batch if any recipient was missed.
func (r *RunLog) restoreApprovalNotifications() {
	if r.opts.OnApprovalNeeded == nil || r.opts.Store == nil {
		return
	}
	pending := make(map[int64]time.Time)
	for _, run := range r.ring {
		if run.Status == RunSuspended && run.Phase == string(AwaitingApproval) {
			if at := approvalEnteredAt(run.History); !at.IsZero() {
				pending[run.Run] = at
			}
		}
	}
	if len(pending) == 0 {
		return
	}
	last := map[int64]int64{}
	for _, row := range loadDeliveryRows(r.opts.Store) {
		if row.Type != SignalSuspend {
			continue
		}
		id, ok := RunOfApprovalNeededDedup(row.DedupKey)
		if !ok || pending[id].IsZero() || row.TriggerSeq < last[id] {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, row.At)
		if err != nil || at.Before(pending[id]) {
			continue
		}
		if prev, seen := last[id]; !seen || prev != row.TriggerSeq {
			last[id] = row.TriggerSeq
			r.approvalNotified[id] = true
		}
		if row.Status != DeliverSent {
			delete(r.approvalNotified, id)
		}
	}
}
