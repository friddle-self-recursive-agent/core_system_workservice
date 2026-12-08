package workflow

// issue #319 triggered 超时收割测试：受理未起跑 run（status=triggered，零 phase/零
// session）超 SweepStuckTTL 无推进=终态缺口——落 failed 收口，不无限占 timer 互斥
//（run35 实证：triggered 5h40m 挡死全 loop timer 拍点）。收割不走 dryRun/apply 闸
//（triggered 无在途执行态可丢）；幂等=翻终态后不再进收割支。

import (
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
)

func seedTriggeredRow(t *testing.T, st runtimestore.Store, run int64, wf, startedAt string) {
	t.Helper()
	if err := st.AppendRun(runtimestore.RunRow{
		Run: run, Workflow: wf, Type: "TimerTick", Phase: "", Status: RunTriggered,
		StartedAt: startedAt, HistoryJSON: "[]",
	}); err != nil {
		t.Fatalf("seed run %d: %v", run, err)
	}
}

// 持久层收割：stale triggered→failed（词形 sweep-triggered）；fresh triggered 不动；幂等。
func TestIssue319SweepStoreReapsStaleTriggered(t *testing.T) {
	st, err := runtimestore.Open("sqlite", "")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()
	now := time.Now().UTC()
	seedTriggeredRow(t, st, 101, "gh-issue-trigger", now.Add(-7*time.Hour).Format(time.RFC3339Nano)) // stale（run35 同形）
	seedTriggeredRow(t, st, 102, "gh-issue-trigger", now.Add(-1*time.Hour).Format(time.RFC3339Nano)) // fresh（TTL 6h 内）
	seedTriggeredRow(t, st, 103, "", now.Add(-2*24*time.Hour).Format(time.RFC3339Nano))              // stale 零投影（Escalate 残留同形）

	rl := NewRunLog(&RunOptions{Store: st})
	cand, swept := rl.SweepStaleSuspendedStore(30*time.Minute, now, false)
	if cand < 2 || swept < 2 {
		t.Fatalf("候选/收割应≥2：candidates=%d swept=%d", cand, swept)
	}
	rows, err := st.ListRuns(100, 0)
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	byRun := map[int64]runtimestore.RunRow{}
	for _, r := range rows {
		byRun[r.Run] = r
	}
	if got := byRun[101]; got.Status != RunFailed {
		t.Fatalf("run101 stale triggered 应收割为 failed：got=%s", got.Status)
	}
	if !strings.Contains(byRun[101].HistoryJSON, "sweep-triggered") {
		t.Fatalf("run101 应留 sweep-triggered 轨迹行：%s", byRun[101].HistoryJSON)
	}
	if got := byRun[102]; got.Status != RunTriggered {
		t.Fatalf("run102 fresh triggered 不应被收割：got=%s", got.Status)
	}
	if got := byRun[103]; got.Status != RunFailed {
		t.Fatalf("run103 stale 零投影 triggered 应收割为 failed：got=%s", got.Status)
	}
	// 幂等：再扫一遍，triggered 面零新增收割（已终态不进支）。
	cand2, swept2 := rl.SweepStaleSuspendedStore(30*time.Minute, now, false)
	if swept2 > cand2 {
		t.Fatalf("第二次扫描收割数不应超候选：candidates=%d swept=%d", cand2, swept2)
	}
	for _, r := range rows {
		if r.Run == 102 && r.Status != RunTriggered {
			t.Fatalf("run102 第二扫后仍应 triggered：got=%s", r.Status)
		}
	}
}

// 环版收割：恢复自持久层的 stale triggered run 在 SweepStaleSuspended 里同样收口并回写。
func TestIssue319SweepRingReapsStaleTriggered(t *testing.T) {
	st, err := runtimestore.Open("sqlite", "")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()
	now := time.Now().UTC()
	seedTriggeredRow(t, st, 201, "gh-issue-trigger", now.Add(-7*time.Hour).Format(time.RFC3339Nano))
	rl := NewRunLog(&RunOptions{Store: st}) // 启动恢复→stale triggered 入环
	_, swept := rl.SweepStaleSuspended(30*time.Minute, now, false)
	if swept < 1 {
		t.Fatalf("环版应收割 stale triggered：swept=%d", swept)
	}
	rows, _ := st.ListRuns(100, 0)
	for _, r := range rows {
		if r.Run == 201 && r.Status != RunFailed {
			t.Fatalf("run201 应回写 failed：got=%s", r.Status)
		}
	}
}
