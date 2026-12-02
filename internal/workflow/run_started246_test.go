// run_started246_test.go —— issue #246：TimerTick 直投受理不写 startedAt 的写面/读面口径。
package workflow

import (
	"testing"
	"time"
)

// TestStartRunNormalizesMissingReceivedAt246 TimerTick 直投（不经 Trigger 骨架）只带
// At 时，StartRun 统一回填 ReceivedAt → StartedAt 与受理首步 history 均非零且同刻。
func TestStartRunNormalizesMissingReceivedAt246(t *testing.T) {
	at := time.Date(2026, 12, 2, 7, 32, 9, 0, time.UTC)
	rl := NewRunLog(nil)
	rl.StartRun(TriggerRecord{
		Seq: 1, Type: "TimerTick", Source: "timer", At: at,
		Route: "workflows/core-workflow", Involved: "Workflow/global/core-workflow",
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "core-workflow", Wired: true})
	runs := rl.State().Runs
	if len(runs) != 1 {
		t.Fatalf("应落一条 run，got=%d", len(runs))
	}
	r := runs[0]
	if r.StartedAt.IsZero() || !r.StartedAt.Equal(at) {
		t.Fatalf("#246 StartedAt 应回填事件时刻 %v，got=%v", at, r.StartedAt)
	}
	if len(r.History) == 0 {
		t.Fatal("#246 受理首步 history 不应缺席")
	}
	for i, h := range r.History {
		ht, err := time.Parse(time.RFC3339Nano, h.At)
		if err != nil || ht.IsZero() {
			t.Fatalf("#246 history[%d].at 应非零：%q err=%v", i, h.At, err)
		}
	}
}

// TestStartRunMissingTimesUsesNow246 At/ReceivedAt 全缺的直投受理也不得落零值。
func TestStartRunMissingTimesUsesNow246(t *testing.T) {
	before := time.Now().UTC().Add(-time.Second)
	rl := NewRunLog(nil)
	rl.StartRun(TriggerRecord{Seq: 1, Type: "TimerTick", Route: "workflows/core-workflow"},
		ExecutorBinding{Executor: ExecWorkflow, Target: "core-workflow", Wired: true})
	r := rl.State().Runs[0]
	if r.StartedAt.IsZero() || r.StartedAt.Before(before) {
		t.Fatalf("#246 时间源全缺应退当前时刻，got=%v", r.StartedAt)
	}
}

// TestEffectiveStartedAtFallback246 读面退化：落值>最早有效 history>unknown。
func TestEffectiveStartedAtFallback246(t *testing.T) {
	at := time.Date(2026, 12, 2, 7, 0, 0, 0, time.UTC)
	if got, src := EffectiveStartedAt(RunRecord{StartedAt: at}); !got.Equal(at) || src != "record" {
		t.Fatalf("落值应 source=record，got=%v/%s", got, src)
	}
	r := RunRecord{History: []HistoryRow{
		{From: "Idle", To: "Analyzing", On: EdgeAdvance}, // 首条无 at（#246 实证）
		{From: "Analyzing", To: "Analyzing", On: EdgeInnerSpawn, At: at.Format(time.RFC3339Nano)},
	}}
	if got, src := EffectiveStartedAt(r); !got.Equal(at) || src != "history" {
		t.Fatalf("零 startedAt 应退最早有效 history，got=%v/%s", got, src)
	}
	if got, src := EffectiveStartedAt(RunRecord{}); !got.IsZero() || src != "unknown" {
		t.Fatalf("无时间源应 source=unknown，got=%v/%s", got, src)
	}
}

// TestHungDuration246 挂死锚=挂起态末条 history（非 startedAt），阈值 20min。
func TestHungDuration246(t *testing.T) {
	now := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	r := RunRecord{
		Status:    RunSuspended,
		StartedAt: now.Add(-2 * time.Hour), // 旧 run startedAt 可能远早于挂起
		History: []HistoryRow{
			{From: "Analyzing", To: "Analyzing", On: EdgeInnerSpawn, At: now.Add(-35 * time.Minute).Format(time.RFC3339Nano)},
			{From: "Analyzing", To: "Analyzing", On: EdgeInnerRetry, At: now.Add(-25 * time.Minute).Format(time.RFC3339Nano)},
		},
	}
	d, ok := HungDuration(r, now)
	if !ok || d != 25*time.Minute {
		t.Fatalf("#246 挂起时长应=25m（末条 history），got=%v ok=%v", d, ok)
	}
	if d <= HungAfter {
		t.Fatalf("#246 >20min 应判挂死，got=%v", d)
	}
	if _, ok := HungDuration(RunRecord{Status: RunRunning}, now); ok {
		t.Fatal("#246 非挂起 run 不应产挂起时长")
	}
}

// TestLastSuspendedAtNoStartedAtFallback246 挂死锚必须来自挂起 history；history 无有效
// at 时返回 unknown，绝不退 StartedAt（否则旧 run 会重新算出天文数字挂起时长）。
func TestLastSuspendedAtNoStartedAtFallback246(t *testing.T) {
	now := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	r := RunRecord{
		Status:    RunSuspended,
		StartedAt: now.Add(-2 * time.Hour),
		History: []HistoryRow{
			{From: "Idle", To: "Analyzing", On: EdgeAdvance}, // 首条迁移无 at（#246 实证）
		},
	}
	if got := LastSuspendedAt(r); !got.IsZero() {
		t.Fatalf("#246 history 无有效 at 时挂死锚应为 unknown，got=%v", got)
	}
	if d, ok := HungDuration(r, now); ok {
		t.Fatalf("#246 挂死锚缺席不应产出挂起时长，got=%v", d)
	}
}
