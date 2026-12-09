// innerfail_regression_test.go —— batch-judge-regression 修复验收：
// ① RunInner err≠nil 不再静默——实现 InnerFailureReporter 时 run 面落 inner-fail 轨迹行
//   （因由可见），run 保持挂起（终态收敛仍归 inner-retry/inner-timeout 闸既有语义）；
// ② 未实现 InnerFailureReporter 的实现侧=零翻转（无 inner-fail 行，原静默词形）；
// ③ InnerFailKeyed 键比对：迟到/跨代失败回执=幂等 noop；
// ④ RunLog.StateBounded 有界快照读：锁空闲=与 State() 同内容。
package workflow

import (
	"testing"
	"time"
)

// innerFailRuns 装配带/不带失败回执面的 inner 单节点 runlog。
func innerFailRuns(report bool) *RunLog {
	agent := &inner127Agent{}
	var rl *RunLog
	if report {
		// 回执面注入真 RunLog——引擎装配同形：实现侧持 RunLog 引用回执。
		rl = NewRunLog(&RunOptions{
			Specs:             SpecFunc(func(string) SpecView { return inner127Spec }),
			InnerRetryBackoff: time.Millisecond,
		})
		rl.opts.InnerAgent = struct {
			InnerAgentRunner
			InnerFailureReporter
		}{agent, rl}
		return rl
	}
	return NewRunLog(&RunOptions{
		Specs:             SpecFunc(func(string) SpecView { return inner127Spec }),
		InnerAgent:        agent,
		InnerRetryBackoff: time.Millisecond,
	})
}

// innerFailWait 派发+执行收尾等待（agent 调用≥1 且 goroutine 落痕窗口）。
func innerFailWait(t *testing.T, rl *RunLog) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(runAt(rl, 0).History) >= 2 {
			time.Sleep(100 * time.Millisecond) // 派发 goroutine 收尾（InnerFailKeyed 落痕）窗口
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("inner 派发未发生（history=%v）", runAt(rl, 0).History)
}

// TestInnerFailReceiptVisible 失败回执面：inner-fail 行落 run history、因由带出、run 仍挂起。
func TestInnerFailReceiptVisible(t *testing.T) {
	rl := innerFailRuns(true)
	rl.StartRun(inner127Rec("fail-rec"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/inner127"})
	rl.Advance() // 落 inner 节点挂起+派发
	innerFailWait(t, rl)
	run := runAt(rl, 0)
	var failRow *HistoryRow
	for i := range run.History {
		if run.History[i].On == EdgeInnerFail {
			failRow = &run.History[i]
		}
	}
	if failRow == nil {
		t.Fatalf("inner-fail 轨迹行缺席——失败回执面未生效（history=%v）", run.History)
	}
	if failRow.Note == "" {
		t.Fatalf("inner-fail 行无因由注记")
	}
	if run.Status != RunSuspended || run.SuspendWhy != SuspendInner {
		t.Fatalf("失败回执后 run 应保持挂起（终态归超时闸）：status=%s why=%s", run.Status, run.SuspendWhy)
	}
}

// TestInnerFailReporterAbsentZeroFlip 实现侧未实现 InnerFailureReporter=零翻转（无 inner-fail 行）。
func TestInnerFailReporterAbsentZeroFlip(t *testing.T) {
	rl := innerFailRuns(false)
	rl.StartRun(inner127Rec("fail-norep"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/inner127"})
	rl.Advance()
	innerFailWait(t, rl)
	run := runAt(rl, 0)
	for _, h := range run.History {
		if h.On == EdgeInnerFail {
			t.Fatalf("未实现回执面时不应落 inner-fail 行（零翻转被破坏）")
		}
	}
}

// TestInnerFailKeyedStaleDrop 迟到/跨代失败回执=幂等 noop（键比对同 InnerDoneKeyed 口径）。
func TestInnerFailKeyedStaleDrop(t *testing.T) {
	rl := innerFailRuns(true)
	rl.StartRun(inner127Rec("fail-stale"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/inner127"})
	rl.Advance()
	innerFailWait(t, rl)
	runID := runAt(rl, 0).Run
	before := len(runAt(rl, 0).History)
	if rl.InnerFailKeyed(runID, "inner:stale:batch-judge#r99", "batch-judge", "迟到回执") {
		t.Fatalf("跨代失败回执不应被接受")
	}
	if after := len(runAt(rl, 0).History); after != before {
		t.Fatalf("跨代回执落了轨迹行：before=%d after=%d", before, after)
	}
}

// TestStateBoundedMatchesState 有界快照读：锁空闲时内容与 State() 一致。
func TestStateBoundedMatchesState(t *testing.T) {
	rl := NewRunLog(&RunOptions{
		Specs: SpecFunc(func(string) SpecView { return inner127Spec }),
	})
	rl.StartRun(inner127Rec("bounded"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/inner127"})
	st, ok := rl.StateBounded(time.Second)
	if !ok {
		t.Fatalf("锁空闲时 StateBounded 不应超时")
	}
	want := rl.State()
	if len(st.Runs) != len(want.Runs) {
		t.Fatalf("有界快照 run 数不符：%d vs %d", len(st.Runs), len(want.Runs))
	}
	for i := range st.Runs {
		if st.Runs[i].Run != want.Runs[i].Run || st.Runs[i].Phase != want.Runs[i].Phase {
			t.Fatalf("有界快照内容漂移 run=%d", st.Runs[i].Run)
		}
	}
}
