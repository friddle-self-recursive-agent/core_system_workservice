// runbatch_test.go —— 「每 10 条 run 终态发一次」扫描面锚测（2026-12-05 用户令「参考
// daily-page-audit 创造一个 workflow-session-analysis……触发条件是 10 条 run 结束」）：
//   - 迁移计数恰一次：10 条非终态→failed 迁移恰发一次 RunBatchDone（terminalCount=10）；
//   - 启动恢复历史行首见不计：NewRunLog 恢复的历史终态行首见登记不冒充迁移；
//   - nil 钩子零翻转：OnRunBatch=nil 时不扫描、终态计数不累计。
package workflow

import (
	"testing"
	"time"
)

func batchTimerRec(seq int64) TriggerRecord {
	return TriggerRecord{
		Seq: seq, Route: "workflows/batch-wf", Source: "timer", Type: TypeTimerTick,
		ReceivedAt: time.Now().UTC(),
	}
}

// acceptRun 受理一条 run（返回 run 序号——后续直接改环内状态词模拟终态迁移）。
func acceptRun(t *testing.T, r *RunLog, seq int64) int64 {
	t.Helper()
	out := r.StartRunOutcome(batchTimerRec(seq), ExecutorBinding{})
	if !out.Accepted {
		t.Fatalf("run %d 受理应成功（reason=%s）", seq, out.Reason)
	}
	return out.RunID
}

// TestRunBatchMigrationCountedOnce 10 条非终态→failed 迁移：恰一次回调、计数=10、
// 同一 run 重复扫描不重复计（迁移恰一次口径）。
func TestRunBatchMigrationCountedOnce(t *testing.T) {
	var calls []RunBatchNote
	r := NewRunLog(&RunOptions{RingSize: 64})
	r.opts.OnRunBatch = func(n int64, last RunRecord) { calls = append(calls, RunBatchNote{n, last}) }
	for i := int64(1); i <= 10; i++ {
		id := acceptRun(t, r, i)
		var q []RunBatchNote
		r.mu.Lock()
		idx := findRing(r, id)
		r.ring[idx].Status = RunRunning
		r.runBatchSweepLocked(&q) // 先登记非终态上拍（未知锚受理即败=首见终态不计——本测试先显式置 running）
		r.ring[idx].Status = RunFailed
		r.runBatchSweepLocked(&q) // 本拍扫描：非终态→failed 迁移
		r.runBatchSweepLocked(&q) // 同拍重复扫描=零重复计（prev==cur 跳过）
		r.mu.Unlock()
		for _, n := range q {
			r.opts.OnRunBatch(n.TerminalCount, n.LastRun)
		}
	}
	if len(calls) != 1 {
		t.Fatalf("恰一次回调，got %d 次（%v）", len(calls), calls)
	}
	if calls[0].TerminalCount != 10 {
		t.Fatalf("terminalCount 应=10，got %d", calls[0].TerminalCount)
	}
	if calls[0].LastRun.Run != 10 {
		t.Fatalf("lastRun 应=第 10 条 run，got run %d", calls[0].LastRun.Run)
	}
	if r.runBatchTerminals != 10 {
		t.Fatalf("进程内终态计数应=10，got %d", r.runBatchTerminals)
	}
}

// TestRunBatchRestoreFirstSeenNotCounted 启动恢复历史终态行首见不冒充迁移：
// 带 Store 恢复后首拍扫描（历史行已终态）不发批量事件、不累计计数。
func TestRunBatchRestoreFirstSeenNotCounted(t *testing.T) {
	st := newTestStore(t)
	rec := batchTimerRec(1)
	r0 := NewRunLog(&RunOptions{Store: st})
	out := r0.StartRunOutcome(rec, ExecutorBinding{})
	r0.mu.Lock()
	idx := findRing(r0, out.RunID)
	r0.ring[idx].Status = RunConverged
	persistAppend("测试终态", st.AppendRun(runToRow(r0.ring[idx])))
	r0.mu.Unlock()

	var calls int
	r := NewRunLog(&RunOptions{Store: st, OnRunBatch: func(int64, RunRecord) { calls++ }})
	var q []RunBatchNote
	r.mu.Lock()
	r.runBatchSweepLocked(&q) // 恢复首拍：历史终态行首见=登记不计数
	r.mu.Unlock()
	if len(q) != 0 || calls != 0 {
		t.Fatalf("恢复历史行首见不计（q=%d calls=%d）", len(q), calls)
	}
	if r.runBatchTerminals != 0 {
		t.Fatalf("恢复首见不应累计终态计数，got %d", r.runBatchTerminals)
	}
}

func findRing(r *RunLog, id int64) int {
	for j := range r.ring {
		if r.ring[j].Run == id {
			return j
		}
	}
	return -1
}

// TestRunBatchNilHookZeroSweep nil 钩子=零扫描零翻转：迁移落定也不累计计数不发词形。
func TestRunBatchNilHookZeroSweep(t *testing.T) {
	r := NewRunLog(&RunOptions{RingSize: 64}) // OnRunBatch=nil
	id := acceptRun(t, r, 1)
	r.mu.Lock()
	r.ring[findRing(r, id)].Status = RunFailed
	var q []RunBatchNote
	r.runBatchSweepLocked(&q)
	r.mu.Unlock()
	if len(q) != 0 {
		t.Fatalf("nil 钩子零扫描零翻转，got %d 条词形", len(q))
	}
	if r.runBatchTerminals != 0 {
		t.Fatalf("nil 钩子不应累计终态计数，got %d", r.runBatchTerminals)
	}
}
