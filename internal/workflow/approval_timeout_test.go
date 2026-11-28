// approval_timeout_test.go —— issue #26 审批挂起超时回收闸验收：
// AwaitingApproval 挂起无 TTL 的清理（批扇出下垃圾审批在 inbox 无限堆积）——落闸锚行
// 起算超阈值 → 失败终态（缺口可见）+ approval-timeout 留痕 + notifyParent + 计数可查询；
// 阈值内/无落闸锚行/不可解析起算点=零翻转（不误杀在途审批）。
package workflow

import (
	"testing"
	"time"
)

// TestApprovalSuspendedTooLong 纯查判定面：末个落闸锚行（To=AwaitingApproval）起算，
// 无落锚行/不可解析/阈值内=不超时，末行刷新起算点（回退人审重新计时）。
func TestApprovalSuspendedTooLong(t *testing.T) {
	const limit = time.Hour
	old := stampNano(time.Now().Add(-2 * time.Hour))
	fresh := stampNano(time.Now().Add(-time.Minute))

	// 无落闸锚行：不判超时（如受理首步 Analyzing）。
	if approvalSuspendedTooLong([]HistoryRow{{From: "Idle", To: "Analyzing", On: EdgeAdvance, At: old}}, limit) {
		t.Fatal("无落闸锚行不应判超时")
	}
	// 落锚行超阈值：超时。
	hist := []HistoryRow{{From: "Planning", To: string(AwaitingApproval), On: SignalSuspend, At: old}}
	if !approvalSuspendedTooLong(hist, limit) {
		t.Fatal("落锚行超阈值应判超时")
	}
	// 阈值内：不超时。
	if approvalSuspendedTooLong([]HistoryRow{{From: "Planning", To: string(AwaitingApproval), On: SignalSuspend, At: fresh}}, limit) {
		t.Fatal("阈值内不应判超时")
	}
	// 末行刷新：旧的落锚行之后有新 judgement 行（To 同 AwaitingApproval）→ 重新计时不超时。
	hist = append(hist, HistoryRow{From: string(AwaitingApproval), To: string(AwaitingApproval), On: EdgeApprovalJudge, At: fresh})
	if approvalSuspendedTooLong(hist, limit) {
		t.Fatal("末行刷新起算点后不应判超时")
	}
	// 起算点不可解析：保守不判超时（不误杀）。
	if approvalSuspendedTooLong([]HistoryRow{{From: "Planning", To: string(AwaitingApproval), On: SignalSuspend, At: "not-a-time"}}, limit) {
		t.Fatal("起算点不可解析不应判超时")
	}
}

// TestApprovalTimeoutGateClosesStaleSuspendedRun 超时闸闭环：闸锚挂起超阈值 → Advance
// 落失败终态 + approval-timeout 留痕 + SuspendWhy 清空 + 计数可见；后续拍不再重复计数。
func TestApprovalTimeoutGateClosesStaleSuspendedRun(t *testing.T) {
	runs := NewRunLog(&RunOptions{ApprovalSuspendTimeout: time.Minute})
	seedAdvance(t, runs, "workflows/core-workflow", "core-workflow", AwaitingApproval, RunSuspended)
	runs.mu.Lock()
	run := &runs.ring[len(runs.ring)-1]
	run.SuspendWhy = SuspendSelfApprove // 自审批窗口同样受 TTL 回收（judge 死=不永久挂死）
	run.History = append(run.History, HistoryRow{From: "Planning", To: string(AwaitingApproval),
		On: SignalSuspend, At: stampNano(time.Now().Add(-2 * time.Minute))})
	runs.mu.Unlock()

	if n := runs.Advance(); n != 0 {
		t.Fatalf("超时闸是状态翻转非相位迁移，不占 advances 计数: n=%d", n)
	}
	got := runAt(runs, 0)
	if got.Status != RunFailed {
		t.Fatalf("超时应落失败终态: status=%s", got.Status)
	}
	if got.SuspendWhy != "" {
		t.Fatalf("超时后 SuspendWhy 应清空: %q", got.SuspendWhy)
	}
	if last := got.History[len(got.History)-1]; last.On != EdgeApprovalTimeout {
		t.Fatalf("末行应=approval-timeout: %q", last.On)
	}
	if n := runs.State().ApprovalTimedOut; n != 1 {
		t.Fatalf("超时计数应=1: n=%d", n)
	}
	// 终态后续拍零动作，计数不滚。
	runs.Advance()
	if n := runs.State().ApprovalTimedOut; n != 1 {
		t.Fatalf("终态不应重复计数: n=%d", n)
	}
}

// TestApprovalTimeoutGateLeavesLiveApprovalAlone 阈值内的挂起审批零翻转（不误杀在途人审）。
func TestApprovalTimeoutGateLeavesLiveApprovalAlone(t *testing.T) {
	runs := NewRunLog(&RunOptions{ApprovalSuspendTimeout: time.Hour})
	seedAdvance(t, runs, "workflows/core-workflow", "core-workflow", AwaitingApproval, RunSuspended)
	runs.mu.Lock()
	run := &runs.ring[len(runs.ring)-1]
	run.History = append(run.History, HistoryRow{From: "Planning", To: string(AwaitingApproval),
		On: SignalSuspend, At: stampNano(time.Now().Add(-time.Minute))})
	runs.mu.Unlock()

	runs.Advance()
	got := runAt(runs, 0)
	if got.Status != RunSuspended || got.Phase != string(AwaitingApproval) {
		t.Fatalf("阈值内挂起应保持原样: %+v", got)
	}
	if n := runs.State().ApprovalTimedOut; n != 0 {
		t.Fatalf("阈值内不应有超时计数: n=%d", n)
	}
}
