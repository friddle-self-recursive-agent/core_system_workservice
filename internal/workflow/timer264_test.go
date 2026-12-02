// timer264_test.go —— issue #264 验收：timer 入口留痕与受理结果投影。
//
// 现场：cored 重启后 20:43/21:43 双拍缺席，rt_trigger_records 里从来没有 timer 行——
// 「没触发」与「触发了但没建 run」完全同形。本节钉住两件事：
//   - timer 到点无论受理/被闸跳过，都落一条 Source=timer/Type=TimerTick 留痕，note 带原因；
//   - RunLog.StartRunOutcome 把 #227/#263/刹车门的跳过节投影成机读 Reason，供调度源留账。
package workflow

import (
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
)

func TestStartRunOutcomeAcceptedAndTimerSkip(t *testing.T) {
	at := time.Date(2026, 12, 2, 19, 43, 47, 0, time.UTC)
	r := NewRunLog(&RunOptions{})
	out := r.StartRunOutcome(timer263Rec(at), batch230Bind())
	if !out.Accepted || out.RunID != 1 || out.Reason != "" {
		t.Fatalf("无在途批时 timer 拍应受理：%+v", out)
	}

	// 在途孵化父 run（#263 现场 16m45s）→ 第二拍被互斥闸跳过，原因必须机读可见。
	incubate := at.Add(-16*time.Minute - 45*time.Second)
	r2 := NewRunLog(&RunOptions{})
	r2.StartRun(batch230Rec("batch-incubator-1796232362", incubate), batch230Bind())
	out = r2.StartRunOutcome(timer263Rec(at), batch230Bind())
	if out.Accepted || out.Reason != StartReasonTimerSkip {
		t.Fatalf("在途批时 timer 拍应返回 timer-skip：%+v", out)
	}
}

func TestTriggerHubRecordsTimerTickWithNote(t *testing.T) {
	store, err := runtimestore.Open("memory", "")
	if err != nil {
		t.Fatal(err)
	}
	h := NewTriggerHub(&TriggerOptions{Store: store})
	at := time.Date(2026, 12, 2, 19, 43, 47, 0, time.UTC)
	h.RecordTimerTick(TriggerRecord{
		Source: "timer", Type: "TimerTick", DedupKey: "timer:global/gh-issue-trigger:1",
		Involved: "Workflow/global/gh-issue-trigger", Route: "workflows/gh-issue-trigger",
		Level: "info", At: at, ReceivedAt: at,
	}, "skipped:timer-skip")
	st := h.State()
	if st.Received != 1 || len(st.Records) != 1 {
		t.Fatalf("timer 拍必须落一条触发留痕：received=%d records=%d", st.Received, len(st.Records))
	}
	rec := st.Records[0]
	if rec.Seq != 1 || rec.Source != SourceTimerTick || rec.Type != TypeTimerTick || rec.Note != "skipped:timer-skip" {
		t.Fatalf("timer 留痕词形/注记不符：%+v", rec)
	}
	// 重启恢复：同一 Store 新 hub 装载历史行，note 不丢（「没触发」与「跳过」可区分）。
	h2 := NewTriggerHub(&TriggerOptions{Store: store})
	st2 := h2.State()
	if len(st2.Records) != 1 || st2.Records[0].Note != "skipped:timer-skip" {
		t.Fatalf("重启后 timer 留痕 note 应保留：%+v", st2.Records)
	}
}
