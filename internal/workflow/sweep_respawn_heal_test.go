// sweep_respawn_heal_test.go —— heal-413 回归：suspended 超阈 sweep 不再直接终态化，
// 先自动 respawn 一次（词形 service-retry，Actor=workflow-engine，StartedAt 锚刷新
// 重新计时），再超阈才落 service-timeout 失败终态。prod 实证 run 30200：inner 重入 1s
// 后被 sweep 按 started_at 老锚 sweep-timeout 直接杀掉，零 respawn 机会。
package workflow

import (
	"strings"
	"testing"
	"time"
)

// sweepRespawnRun 推进一条 run 到 service 挂起（真实引擎——不走旁路）。
func sweepRespawnRun(t *testing.T) (*RunLog, *fakeSpawner) {
	t.Helper()
	spawner := &fakeSpawner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return w5svcDevSpec }), ServiceSpawns: spawner})
	runs.StartRun(w5svcRec("sweep-heal-1"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	for i := 0; i < 5; i++ {
		runs.Advance()
		st := runs.State()
		if len(st.Runs) > 0 && st.Runs[0].Status == RunSuspended && st.Runs[0].SuspendWhy == SuspendService {
			return runs, spawner
		}
	}
	t.Fatal("run 未落到 service 挂起")
	return nil, nil
}

// TestSweepSuspendedOverdueRespawnOnce 超阈首拍=respawn（不终态）；再超阈=service-timeout 终态。
func TestSweepSuspendedOverdueRespawnOnce(t *testing.T) {
	runs, spawner := sweepRespawnRun(t)
	runs.mu.Lock()
	started := runs.ring[0].StartedAt
	runs.mu.Unlock()
	before := len(spawner.seen)

	// 未超阈：零候选零动作。
	if c, s := runs.SweepStaleSuspended(30*time.Minute, started.Add(time.Minute), false); c != 0 || s != 0 {
		t.Fatalf("未超阈不应有候选/收敛，得 %d/%d", c, s)
	}

	// 超阈首拍：respawn 一次——run 保持挂起、service-retry 行（Actor=workflow-engine）、
	// auto-respawn 介入点、StartedAt 锚刷新（重新计时）、新拉起派发。
	now := started.Add(2 * time.Hour) // 稳超任何生效阈值（缺省 30m / 分档 70m）
	if c, s := runs.SweepStaleSuspended(30*time.Minute, now, false); c != 1 || s != 0 {
		t.Fatalf("超阈首拍应候选=1 收敛=0（respawn 非终态），得 %d/%d", c, s)
	}
	last := runAt(runs, 0)
	if last.Status != RunSuspended || last.SuspendWhy != SuspendService {
		t.Fatalf("respawn 拍应保持 service 挂起，得 %s/%s", last.Status, last.SuspendWhy)
	}
	h, ok := w5svcHistRow(last, EdgeServiceRetry)
	if !ok || h.Actor != "workflow-engine" || !strings.Contains(h.Note, "respawn") {
		t.Fatalf("超阈首拍应落 service-retry 行（Actor=workflow-engine，Note=respawn），得 %+v", h)
	}
	sawAuto := false
	for _, iv := range last.Interventions {
		if iv.Kind == InterventionAutoRespawn && iv.Actor == "workflow-engine" {
			sawAuto = true
		}
	}
	if !sawAuto {
		t.Fatalf("sweep respawn 应落 auto-respawn 介入点（Actor=workflow-engine）: %+v", last.Interventions)
	}
	runs.mu.Lock()
	refreshed := runs.ring[0].StartedAt
	runs.mu.Unlock()
	if !refreshed.Equal(now) {
		t.Fatalf("respawn 应刷新 StartedAt 锚重新计时（期望 %v），得 %v", now, refreshed)
	}
	if len(spawner.seen) != before+1 {
		t.Fatalf("respawn 拍应再派发拉起 1 次（%d→%d），得 %d", before, before+1, len(spawner.seen))
	}

	// respawn 后再超阈：service-timeout 失败终态（不再派发）。
	now2 := refreshed.Add(2 * time.Hour)
	if c, s := runs.SweepStaleSuspended(30*time.Minute, now2, false); c != 1 || s != 1 {
		t.Fatalf("再超阈应候选=1 收敛=1（终态），得 %d/%d", c, s)
	}
	last = runAt(runs, 0)
	if last.Status != RunFailed {
		t.Fatalf("再超阈应落失败终态，得 %s", last.Status)
	}
	if h, ok := w5svcHistRow(last, "service-timeout"); !ok || !strings.Contains(h.Note, "respawn") {
		t.Fatalf("终态应落 service-timeout 行（Note=已 respawn 过），得 %+v", h)
	}
	if len(spawner.seen) != before+1 {
		t.Fatalf("终态拍不应再派发，得 %d", len(spawner.seen))
	}
}

// TestSweepSuspendedFanoutNoRespawn fanout 挂起（子链已在册重派会双跑）超阈直落
// service-timeout 终态——不 respawn。
func TestSweepSuspendedFanoutNoRespawn(t *testing.T) {
	spawner := &fakeSpawner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return w5svcDevSpec }), ServiceSpawns: spawner})
	runs.StartRun(w5svcRec("sweep-heal-2"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	for i := 0; i < 5; i++ {
		runs.Advance()
		st := runs.State()
		if len(st.Runs) > 0 && st.Runs[0].Status == RunSuspended {
			break
		}
	}
	runs.mu.Lock()
	run := &runs.ring[0]
	run.SuspendWhy = SuspendFanout
	started := run.StartedAt
	runs.mu.Unlock()
	if c, s := runs.SweepStaleSuspended(30*time.Minute, started.Add(2*time.Hour), false); c != 1 || s != 1 {
		t.Fatalf("fanout 超阈应候选=1 收敛=1（不 respawn 直落终态），得 %d/%d", c, s)
	}
	last := runAt(runs, 0)
	if last.Status != RunFailed {
		t.Fatalf("fanout 超阈应落失败终态，得 %s", last.Status)
	}
	if _, ok := w5svcHistRow(last, EdgeServiceRetry); ok {
		t.Fatal("fanout 挂起不应 respawn（不落 service-retry 行）")
	}
}
