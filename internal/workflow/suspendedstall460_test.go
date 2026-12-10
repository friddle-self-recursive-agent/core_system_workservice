// suspendedstall460_test.go —— 挂起停滞主动探测闸验收（2026-12-09 用户裁定）：
//   - 停滞（无进度反馈超阈值）suspended → 留 stall-probe 介入点 + ManualResume 自动纠正；
//   - 纠正不了（respawn/skip 均被拒）或纠正后仍停滞超阈值 → 失败终态 + 父 join；
//   - 有进度反馈 / AwaitingApproval 相位 / 新鲜 stalled 纠正窗口内 → 不碰（零误杀）。
package workflow

import (
	"strings"
	"testing"
	"time"
)

func nowRFC(n time.Time) string { return n.UTC().Format(time.RFC3339Nano) }

// newStallTestLog 环内放一个停滞 suspended run（最近 History 行=old）。
func newStallTestLog(t *testing.T, old time.Time) *RunLog {
	t.Helper()
	r := NewRunLog(&RunOptions{RingSize: 8})
	r.mu.Lock()
	run := RunRecord{Run: 501, Workflow: "wf", Status: RunSuspended, Phase: string(Executing), SuspendWhy: "mystery", StartedAt: old.Add(-time.Hour)}
	run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: "advance", At: nowRFC(old)})
	r.ring = append(r.ring, run)
	r.mu.Unlock()
	return r
}

func TestStallSweepFailsUnprobeableStalledRun(t *testing.T) {
	r := newStallTestLog(t, time.Now().Add(-2*DefaultSuspendedStallTimeout))
	r.mu.Lock()
	r.ring[0].SuspendWhy = SuspendFanout
	r.ring[0].SubRuns = []SubRunRef{{Run: 9, Status: "running", ItemKey: "k"}} // respawn/skip 双拒——纠正不了
	r.mu.Unlock()
	failed := r.SuspendedStallSweepTick()
	if len(failed) != 1 || failed[0] != 501 {
		t.Fatalf("纠正不了（无执行器=两动作被拒）应失败终态: %v", failed)
	}
	r.mu.Lock()
	run := &r.ring[0]
	if run.Status != RunFailed || run.SuspendWhy != "" {
		t.Fatalf("应失败终态且清 SuspendWhy: %+v", run)
	}
	kinds := map[string]int{}
	for _, iv := range run.Interventions {
		kinds[iv.Kind]++
	}
	if kinds[InterventionStallProbe] < 2 {
		t.Fatalf("应留探测+终态介入点: %v", kinds)
	}
	hasTimeoutRow := false
	for _, h := range run.History {
		if h.On == EdgeStallTimeout && strings.Contains(h.Note, "失败终态") {
			hasTimeoutRow = true
		}
	}
	r.mu.Unlock()
	if !hasTimeoutRow {
		t.Fatal("应留 suspended-stall-timeout 轨迹行")
	}
}

func TestStallSweepSkipsFreshAndApproval(t *testing.T) {
	old := time.Now().Add(-2 * DefaultSuspendedStallTimeout)
	r := NewRunLog(&RunOptions{RingSize: 8})
	r.mu.Lock()
	fresh := RunRecord{Run: 601, Status: RunSuspended, Phase: string(Executing), StartedAt: time.Now().Add(-time.Minute)}
	fresh.History = append(fresh.History, HistoryRow{On: "advance", At: nowRFC(time.Now().Add(-time.Minute))})
	approval := RunRecord{Run: 602, Status: RunSuspended, Phase: string(AwaitingApproval), StartedAt: old}
	approval.History = append(approval.History, HistoryRow{On: "advance", At: nowRFC(old)})
	r.ring = append(r.ring, fresh, approval)
	r.mu.Unlock()
	if failed := r.SuspendedStallSweepTick(); len(failed) != 0 {
		t.Fatalf("新鲜/审批窗不应收口: %v", failed)
	}
}

func TestStallStrike2AfterProbeOverdue(t *testing.T) {
	// 已探过且探后仍停滞超阈值 → 直接失败终态（strike 2）。
	old := time.Now().Add(-4 * DefaultSuspendedStallTimeout)
	r := newStallTestLog(t, old)
	r.mu.Lock()
	run := &r.ring[0]
	at := nowRFC(time.Now().Add(-2 * DefaultSuspendedStallTimeout))
	run.Interventions = append(run.Interventions, HumanIntervention{Kind: InterventionStallProbe, At: at})
	run.History = append(run.History, HistoryRow{On: EdgeStallProbe, At: at}) // 探后无任何新进度行
	r.mu.Unlock()
	if failed := r.SuspendedStallSweepTick(); len(failed) != 1 {
		t.Fatalf("探后仍停滞应失败终态: %v", failed)
	}
}

func TestStallThresholdOverride(t *testing.T) {
	r := NewRunLog(&RunOptions{RingSize: 8, SuspendedStallTimeout: time.Minute})
	r.mu.Lock()
	run := RunRecord{Run: 701, Status: RunSuspended, Phase: string(Executing), StartedAt: time.Now().Add(-10 * time.Minute)}
	run.History = append(run.History, HistoryRow{On: "advance", At: nowRFC(time.Now().Add(-5 * time.Minute))}) // 30m 缺省下算新鲜
	r.ring = append(r.ring, run)
	r.mu.Unlock()
	r.SuspendedStallSweepTick()
	r.mu.Lock()
	probed := false
	for _, iv := range r.ring[0].Interventions {
		if iv.Kind == InterventionStallProbe {
			probed = true
		}
	}
	status := r.ring[0].Status
	r.mu.Unlock()
	if !probed {
		t.Fatal("覆盖阈值=1min 时 5min 无进度应触发探测纠正")
	}
	if status != RunRunning && status != RunFailed {
		t.Fatalf("纠正动作应已受理（running）或收口（failed），得 %s", status)
	}
}

func TestStallRetryRowsDoNotResetClock(t *testing.T) {
	// 重试循环假活：真实进度停在 2h 前，其后每 15min 一条 inner-retry 行——
	// 停滞时钟不得被重试行洗掉（2026-12-10 产线 31913-31917 八小时挂起实证）。
	r := NewRunLog(&RunOptions{RingSize: 8})
	r.mu.Lock()
	base := time.Now().Add(-2 * time.Hour)
	run := RunRecord{Run: 801, Status: RunSuspended, Phase: string(Executing), SuspendWhy: SuspendInner, StartedAt: base}
	run.History = append(run.History, HistoryRow{On: "advance", At: nowRFC(base)})
	for i := 1; i <= 8; i++ { // 2h 内 8 次 retry——旧口径每次都把时钟拉回「新鲜」
		run.History = append(run.History, HistoryRow{On: EdgeInnerRetry, At: nowRFC(base.Add(time.Duration(i) * 15 * time.Minute))})
	}
	r.ring = append(r.ring, run)
	r.mu.Unlock()
	failed := r.SuspendedStallSweepTick()
	r.mu.Lock()
	probed := false
	for _, iv := range r.ring[0].Interventions {
		if iv.Kind == InterventionStallProbe {
			probed = true
		}
	}
	status := r.ring[0].Status
	r.mu.Unlock()
	if !probed {
		t.Fatal("重试行不应洗掉停滞时钟——应触发探测纠正")
	}
	if len(failed) > 0 && status != RunFailed {
		t.Fatalf("收口必须伴随失败终态: %v %s", failed, status)
	}
}
