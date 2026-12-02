// timerskip263_test.go —— issue #263 验收：定时拍撞在途孵化批不再并跑第二批。
//
// 现场（2026-12-02）：孵化父 run 1207 起于 17:26:02Z，timer 拍 17:42:47Z（+16m45s，
// 已出 #227 的 10m join 窗）又起父 run 1208——两批各走 inner-spawn，同一批 open issue
// 会被扇出两遍。判别器：
//   - 窗口外 timer 拍命中非终态 gh-issue-trigger 父 run → 不落新 run，TimerSkipped 可见，
//     父 run history 落 timer-skip 行（不静默）；
//   - 父 run 终态后下一拍照常受理（跳过=推迟一拍，不是永久豁免）；
//   - 窗口内 timer 入口仍走 #227 join（既有行为面零翻转）；
//   - 其它 workflow 的 timer / 子 run 零作用。
package workflow

import (
	"bytes"
	"log"
	"strings"
	"testing"
	"time"
)

func timer263Rec(at time.Time) TriggerRecord {
	return TriggerRecord{
		Seq: 1, Type: timerTickType, Source: "timer",
		DedupKey: "timer:global/gh-issue-trigger:" + at.Format(time.RFC3339),
		Involved: "Workflow/global/gh-issue-trigger",
		Route:    "workflows/gh-issue-trigger", Owner: "global", ReceivedAt: at,
	}
}

// Test263TimerTickSkipsWhileBatchParentInFlight 现场时间线回归：孵化批在途 16m45s 后
// timer 拍到点——不再起第二个父 run（旧实现 = 1207/1208 双父并跑）。
func Test263TimerTickSkipsWhileBatchParentInFlight(t *testing.T) {
	var buf bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(prevOut); log.SetFlags(prevFlags) })

	r := NewRunLog(&RunOptions{})
	incubate := time.Date(2026, 12, 2, 17, 26, 2, 0, time.UTC)
	r.StartRun(batch230Rec("batch-incubator-1796232362", incubate), batch230Bind())

	fire := incubate.Add(16*time.Minute + 45*time.Second) // = 17:42:47Z，1208 起拍时刻
	r.StartRun(timer263Rec(fire), batch230Bind())

	st := r.State()
	if len(st.Runs) != 1 || st.Started != 1 {
		t.Fatalf("在途孵化批时 timer 拍不应新起父 run：runs=%d started=%d", len(st.Runs), st.Started)
	}
	if st.TimerSkipped != 1 {
		t.Fatalf("跳过必须计数可见：timerSkipped=%d", st.TimerSkipped)
	}
	parent := st.Runs[0]
	last := parent.History[len(parent.History)-1]
	if last.On != EdgeTimerSkip {
		t.Fatalf("父 run 应落 timer-skip 轨迹行：%+v", parent.History)
	}
	if !strings.Contains(last.Note, "timer:global/gh-issue-trigger:") || !strings.Contains(last.Note, "parent=1") {
		t.Fatalf("timer-skip 注记应带被跳过的拍与被撞父 run 锚：%q", last.Note)
	}
	if out := buf.String(); !strings.Contains(out, "timer-skip") || !strings.Contains(out, "parent=1") {
		t.Fatalf("跳过必须落 stderr 行（不静默）：%q", out)
	}
}

// Test263TimerTickStartsAfterParentTerminal 父 run 终态后下一拍照常受理（跳过≠永久豁免）。
func Test263TimerTickStartsAfterParentTerminal(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	incubate := time.Date(2026, 12, 2, 17, 26, 2, 0, time.UTC)
	r.StartRun(batch230Rec("batch-incubator-1796232362", incubate), batch230Bind())

	// 模拟 1207 收敛为失败终态（#127 inner 无回执超时闸的落点）。
	r.mu.Lock()
	r.ring[0].Status = RunFailed
	r.mu.Unlock()

	r.StartRun(timer263Rec(incubate.Add(30*time.Minute)), batch230Bind())
	st := r.State()
	if len(st.Runs) != 2 || st.Started != 2 {
		t.Fatalf("父 run 终态后 timer 拍应照常受理：runs=%d started=%d", len(st.Runs), st.Started)
	}
	if st.TimerSkipped != 0 {
		t.Fatalf("无在途父 run 不应计跳过：timerSkipped=%d", st.TimerSkipped)
	}
}

// Test263InWindowTimerStillJoins #227 既有口径零翻转：同窗内 timer 入口仍 join（计
// BatchJoined 而非 TimerSkipped，不落 timer-skip 行）。
func Test263InWindowTimerStillJoins(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	incubate := time.Date(2026, 12, 2, 17, 26, 2, 0, time.UTC)
	r.StartRun(batch230Rec("batch-incubator-1796232362", incubate), batch230Bind())
	r.StartRun(timer263Rec(incubate.Add(2*time.Minute)), batch230Bind())

	st := r.State()
	if len(st.Runs) != 1 || st.BatchJoined != 1 || st.TimerSkipped != 0 {
		t.Fatalf("同窗 timer 应走 #227 join：runs=%d joined=%d skipped=%d",
			len(st.Runs), st.BatchJoined, st.TimerSkipped)
	}
	for _, row := range st.Runs[0].History {
		if row.On == EdgeTimerSkip {
			t.Fatalf("同窗 join 不应落 timer-skip 行：%+v", row)
		}
	}
}

// Test263StaleParentDoesNotBlockTimerForever 陈旧在途行不永久豁免 timer 兜底：
// 进程重启恢复出的孤儿行（超龄/起始不可考）不再挡拍，且留一行 stale-parent 说明。
func Test263StaleParentDoesNotBlockTimerForever(t *testing.T) {
	var buf bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(prevOut); log.SetFlags(prevFlags) })

	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	// 超龄（>6h）悬浮父 run：不再挡拍。
	r := NewRunLog(&RunOptions{})
	r.StartRun(batch230Rec("batch-incubator-stale", t0), batch230Bind())
	r.StartRun(timer263Rec(t0.Add(7*time.Hour)), batch230Bind())
	st := r.State()
	if len(st.Runs) != 2 || st.TimerSkipped != 0 {
		t.Fatalf("超龄父 run 不应永久挡拍：runs=%d skipped=%d", len(st.Runs), st.TimerSkipped)
	}
	if out := buf.String(); !strings.Contains(out, "stale-parent") || !strings.Contains(out, "parent=1") {
		t.Fatalf("失活行不挡拍须留说明（防读成互斥闸失效）：%q", out)
	}

	// 起始时刻不可考（重启恢复零值行）：同样不挡拍（#227 join 的「不可考不判」同口径）。
	r2 := NewRunLog(&RunOptions{})
	r2.StartRun(batch230Rec("batch-incubator-unknown", t0), batch230Bind())
	r2.mu.Lock()
	r2.ring[0].StartedAt = time.Time{}
	r2.mu.Unlock()
	r2.StartRun(timer263Rec(t0.Add(time.Minute)), batch230Bind())
	if st := r2.State(); len(st.Runs) != 2 || st.TimerSkipped != 0 {
		t.Fatalf("起始不可考的父 run 不应挡拍：runs=%d skipped=%d", len(st.Runs), st.TimerSkipped)
	}
}

// Test263OtherWorkflowAndChildTimerUnaffected 零翻转面：非 gh-issue-trigger 的 timer 拍、
// 以及子 run 入口都不受互斥闸作用。
func Test263OtherWorkflowAndChildTimerUnaffected(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	t0 := time.Date(2026, 12, 2, 17, 26, 2, 0, time.UTC)
	r.StartRun(parentBatchRec("GhIssueEvent", "gh-issue:core_system_workservice:263",
		"Repository/global/core_system_workservice#263", t0),
		ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})

	// 其它 workflow 的 timer 拍：照常起 run。
	other := timer263Rec(t0.Add(time.Minute))
	other.DedupKey = "timer:global/other-workflow:x"
	other.Involved = "Workflow/global/other-workflow"
	other.Route = "workflows/other-workflow"
	r.StartRun(other, ExecutorBinding{Executor: ExecWorkflow, Target: "other-workflow"})

	// 子 run（ParentRun>0）即便词形是 timer 也不拦（fanout 子链的 entry 事件）。
	child := timer263Rec(t0.Add(2 * time.Minute))
	child.ParentRun = 1
	r.StartRun(child, ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})

	st := r.State()
	if len(st.Runs) != 3 || st.Started != 3 {
		t.Fatalf("异 workflow / 子 run 不应被互斥闸拦：runs=%d started=%d", len(st.Runs), st.Started)
	}
	if st.TimerSkipped != 0 {
		t.Fatalf("零翻转面不应计跳过：timerSkipped=%d", st.TimerSkipped)
	}
}
