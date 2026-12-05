// fanout_nested291_test.go —— #291 根因①占位短路：NestedSpawnBlocked 升级挂起（不建子 run、
// 不派发会话——blocked-with-cause 落轨迹 + OnEscalate 上报 + EscalateResume 可续）。
package workflow

import (
	"strings"
	"testing"
	"time"
)

// nestedSuspendFixture 父 run #1 扇出挂起（SubRuns 空——嵌套派发被 gate 拒绝的现场词形）。
func nestedSuspendFixture(onEscalate func(RunRecord, string, string, string)) *RunLog {
	runs := NewRunLog(&RunOptions{OnEscalate: onEscalate})
	runs.mu.Lock()
	defer runs.mu.Unlock()
	runs.ring = []RunRecord{
		{
			Run: 1, Workflow: "gh-issue-trigger", SpecSource: "object",
			Phases:      []string{"Idle", "Planning", "Reporting"},
			Transitions: []TransitionRow{{From: "Idle", On: EdgeAdvance, To: "Planning"}, {From: "Planning", On: EdgeFanoutComplete, To: "Reporting"}},
			Phase:       "Planning",
			Status:      RunSuspended,
			SuspendWhy:  SuspendFanout,
			StartedAt:   time.Now(),
		},
	}
	return runs
}

func TestNestedSpawnBlocked291Escalates(t *testing.T) {
	got := make(chan string, 1)
	runs := nestedSuspendFixture(func(run RunRecord, reason, target, notify string) { got <- reason })
	if !runs.NestedSpawnBlocked(1, "占位短路：上溯无 Repository 锚，不派发会话") {
		t.Fatalf("NestedSpawnBlocked 应命中")
	}
	r := runAt(runs, 0)
	if r.Status != RunSuspended || r.SuspendWhy != SuspendEscalate || Phase(r.Phase) != Paused {
		t.Fatalf("应升级挂起: {status=%s why=%s phase=%s}", r.Status, r.SuspendWhy, r.Phase)
	}
	if len(r.History) == 0 || !strings.Contains(r.History[len(r.History)-1].Note, "不派发会话") {
		t.Fatalf("blocked-with-cause 应落轨迹: %+v", r.History)
	}
	if reason := <-got; !strings.Contains(reason, "占位短路") {
		t.Fatalf("OnEscalate 应上报因由: %q", reason)
	}
	// 人批续行面可用：EscalateResume 还原 PausedFrom 回 running。
	r2 := runAt(runs, 0)
	if !runs.EscalateResume(1) {
		t.Fatalf("EscalateResume 应可续")
	}
	_ = r2
	if r3 := runAt(runs, 0); r3.Status != RunRunning || r3.SuspendWhy != "" {
		t.Fatalf("续行后应回 running: {status=%s why=%s}", r3.Status, r3.SuspendWhy)
	}
	// 不存在 run=零动作。
	if runs.NestedSpawnBlocked(99, "x") {
		t.Fatalf("不存在 run 应零动作")
	}
}
