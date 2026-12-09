// w6resume_observe_test.go —— issue #90 会话账本活性观测面验收：
//  1. live/long-task/healed 新鲜租约=可证活；ended=死会话终结事实（非完成回执）；
//  2. suspected-stall/escalated/陈旧/无行/空锚=不可证活（诚实缺口，不冒充活）；
//  3. 同名多会话取 updated_at 最新行；精确锚匹配不做 task 名兜底；
//  4. 可注入 alive 闭包逐锚复用。
package scheduler

import (
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
)

func TestW6ResumeObserveLedgerAliveStates(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	window := 10 * time.Minute
	rows := []opslog.SessionHeartbeat{
		{SessionID: "s-live", State: opslog.SessionStateLive, UpdatedAt: now.Add(-time.Minute)},
		{SessionID: "s-long", State: opslog.SessionStateLongTask, UpdatedAt: now.Add(-2 * time.Minute)},
		{SessionID: "s-healed", State: opslog.SessionStateHealed, UpdatedAt: now.Add(-30 * time.Second)},
		{SessionID: "s-ended", State: opslog.SessionStateEnded, UpdatedAt: now.Add(-time.Minute)},
		{SessionID: "s-stall", State: opslog.SessionStateSuspectedStall, UpdatedAt: now.Add(-time.Minute)},
		{SessionID: "s-esc", State: opslog.SessionStateEscalated, UpdatedAt: now.Add(-time.Minute)},
		{SessionID: "s-stale", State: opslog.SessionStateLive, UpdatedAt: now.Add(-30 * time.Minute)},
	}
	alive := W6ResumeAliveFromLedger(rows, now, window)
	for _, id := range []string{"s-live", "s-long", "s-healed"} {
		if !alive(id) {
			t.Fatalf("会话 %s 新鲜 live 类应可证活", id)
		}
	}
	for _, id := range []string{"s-ended", "s-stall", "s-esc", "s-stale", "s-unknown", ""} {
		if alive(id) {
			t.Fatalf("会话 %q 应判不可证活（ended/判定态/陈旧/无行/空锚）", id)
		}
	}
	// ended 是「会话终结事实」，视图须显式带 Ended=true（供恢复面报缺口，非完成）。
	v := ObserveW6ResumeSession(rows, "s-ended", now, window)
	if !v.Known || !v.Ended || v.State != opslog.SessionStateEnded || !v.Fresh {
		t.Fatalf("ended 视图应带事实载荷: %+v", v)
	}
	// 无行=未知（Known=false，绝不把查不到冒充活或完成）。
	if v := ObserveW6ResumeSession(rows, "s-unknown", now, window); v.Known || v.Ended || v.Fresh {
		t.Fatalf("无行视图应全零值: %+v", v)
	}
}

func TestW6ResumeObserveLatestRowWinsAndExactAnchor(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	window := 10 * time.Minute
	rows := []opslog.SessionHeartbeat{
		{SessionID: "s-1", State: opslog.SessionStateLive, TaskName: "task-a", UpdatedAt: now.Add(-5 * time.Minute)},
		{SessionID: "s-1", State: opslog.SessionStateEnded, TaskName: "task-a", UpdatedAt: now.Add(-time.Minute)}, // 尾写胜
		{SessionID: "s-2", State: opslog.SessionStateLive, TaskName: "task-a", UpdatedAt: now},
	}
	v := ObserveW6ResumeSession(rows, "s-1", now, window)
	if v.State != opslog.SessionStateEnded || !v.Ended {
		t.Fatalf("同名多会话应取 updated_at 最新行（ended），得 %+v", v)
	}
	// 精确锚匹配：task 名相同不能让 s-1 命中 s-2 的 live 行。
	if alive := W6ResumeAliveFromLedger(rows, now, window)("s-1"); alive {
		t.Fatal("精确锚 s-1 已 ended，不能因同 task 名的 s-2 live 而误判可证活")
	}
	if !W6ResumeAliveFromLedger(rows, now, window)("s-2") {
		t.Fatal("精确锚 s-2 live 应可证活")
	}
}

func TestW6ResumeObserveFreshWindowDefault(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	v := W6ResumeSessionView{Known: true, State: opslog.SessionStateLive, Fresh: true}
	if !W6ResumeLedgerAlive(v, now, 0) {
		t.Fatal("freshWindow<=0 应走缺省 10min（新鲜 live 可证活）")
	}
	v.At = now.UTC().Format(time.RFC3339Nano)
	if !W6ResumeAliveFromLedger([]opslog.SessionHeartbeat{{SessionID: "s", State: opslog.SessionStateLive, UpdatedAt: now.Add(-9 * time.Minute)}}, now, 0)("s") {
		t.Fatal("缺省窗口内 9min 龄应可证活")
	}
	if W6ResumeAliveFromLedger([]opslog.SessionHeartbeat{{SessionID: "s", State: opslog.SessionStateLive, UpdatedAt: now.Add(-11 * time.Minute)}}, now, 0)("s") {
		t.Fatal("缺省窗口外 11min 龄应不可证活")
	}
}
