// issue259_joinbudget_test.go —— #259 验收：
//  1. 无 worktree/零 diff 的 connectops 错误=确定性别重试——OpsFatalEvidence 直接 failed
//     （error 行 + fatal 终态行），不再进入 15min connectops-retry 梯子；
//  2. 父 run fanout join 子链预算：子 run 自首个重试行起挂起 >20min → 父 run 直接
//     failed + Escalate（run 1181 等 51min 的形态）。
package workflow

import (
	"strings"
	"testing"
	"time"
)

// Test259OpsFatalSkipsRetryLadder 确定性失败不进重试梯：失败终态后 Advance 不再派发。
func Test259OpsFatalSkipsRetryLadder(t *testing.T) {
	runner := &countedOpsRunner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return opsSpec }), ConnectOpsRunner: runner})
	runs.StartRun(opsRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"})
	runs.Advance() // Idle→Deploying（connectops 落点挂起，首次派发）
	deadline := time.Now().Add(2 * time.Second)
	for runner.count() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("首次派发未受理（2s 超时）")
		}
		time.Sleep(5 * time.Millisecond)
	}
	st := runs.State()
	last := st.Runs[len(st.Runs)-1]

	// 桥侧无 worktree 分支调用 OpsFatalEvidence（同 ops_bridge 词形）。
	runs.OpsFatalEvidence(last.Run, last.Workflow,
		"无 worktree=无改动可审（issue 259 fix 项未建分支/提交，审计拒绝在基线上冒充通过）", `{"connector":"connectops-code-audit","op":"audit"}`)

	st = runs.State()
	last = st.Runs[len(st.Runs)-1]
	if last.Status != RunFailed {
		t.Fatalf("确定性失败应直接 failed，得 %s/%s", last.Status, last.SuspendWhy)
	}
	if last.SuspendWhy != "" {
		t.Fatalf("失败终态应清 suspendWhy，得 %q", last.SuspendWhy)
	}
	var sawError, sawFatal bool
	for _, h := range last.History {
		if h.On == EdgeOpsError {
			sawError = true
		}
		if h.On == EdgeOpsFatal {
			sawFatal = true
			if !strings.Contains(h.Note, "确定性失败") || !strings.Contains(h.Note, "issue 259") {
				t.Fatalf("fatal 行应带缺口因由，得 %q", h.Note)
			}
			if !strings.Contains(h.Evidence, "connectops-code-audit") {
				t.Fatalf("fatal 行应保留派发证据，得 %q", h.Evidence)
			}
		}
	}
	if !sawError || !sawFatal {
		t.Fatalf("应同时落 connectops-error 与 connectops-fatal，得 %+v", last.History)
	}

	// 再推进一拍：失败终态不迁移、不再派发（旧路径会在 15min 后 connectops-retry）。
	runs.Advance()
	if got := runner.count(); got != 1 {
		t.Fatalf("确定性失败后不应再派发 RunOp，次数=%d，欲 1", got)
	}
}

// Test259ParentJoinChildRetryBudget 子链在重试态超预算 → 父 run failed + Escalate。
func Test259ParentJoinChildRetryBudget(t *testing.T) {
	var escalated []string
	runs := NewRunLog(&RunOptions{OnEscalate: func(_ RunRecord, reason, _, _ string) {
		escalated = append(escalated, reason)
	}})
	now := time.Now()
	parent := RunRecord{
		Run: 1181, Workflow: "gh-issue-trigger", Phase: "Planning",
		Status: RunSuspended, SuspendWhy: SuspendFanout,
		SubRuns: []SubRunRef{{Run: 1187, ItemKey: "259", Status: SubRunSpawned}},
		History: []HistoryRow{{From: "Planning", To: "Planning", On: EdgeFanoutSpawn, At: stampNano(now.Add(-30 * time.Minute))}},
	}
	child := RunRecord{
		Run: 1187, Workflow: "gh-issue-trigger", ParentRun: 1181, Phase: "Executing",
		Status: RunSuspended, SuspendWhy: SuspendService,
		History: []HistoryRow{
			{From: "Executing", To: "Executing", On: EdgeServiceSpawn, At: stampNano(now.Add(-22 * time.Minute))},
			{From: "Executing", To: "Executing", On: EdgeServiceRetry, At: stampNano(now.Add(-21 * time.Minute))},
		},
	}
	runs.mu.Lock()
	runs.ring = []RunRecord{parent, child}
	runs.mu.Unlock()

	runs.Advance()
	st := runs.State()
	var got *RunRecord
	for i := range st.Runs {
		if st.Runs[i].Run == 1181 {
			got = &st.Runs[i]
		}
	}
	if got == nil || got.Status != RunFailed {
		t.Fatalf("子链重试超预算后父 run 应 failed，得 %+v", got)
	}
	last := got.History[len(got.History)-1]
	if last.On != EdgeFanoutBudget || !strings.Contains(last.Note, "1187") || !strings.Contains(last.Note, "阈值") {
		t.Fatalf("父 run 应落 fanout-budget 终态行并带子 run/阈值，得 %+v", last)
	}
	if len(escalated) != 1 || !strings.Contains(escalated[0], "join 子链预算超限") {
		t.Fatalf("应 Escalate 一次并带预算因由，得 %v", escalated)
	}
}

// Test259ParentJoinBudgetIgnoresHealthyChild 子 run 已恢复 running / 未超预算 → 父不误杀。
func Test259ParentJoinBudgetIgnoresHealthyChild(t *testing.T) {
	runs := NewRunLog(&RunOptions{})
	now := time.Now()
	newParent := func() RunRecord {
		return RunRecord{Run: 1, Workflow: "wf", Phase: "Planning", Status: RunSuspended, SuspendWhy: SuspendFanout,
			SubRuns: []SubRunRef{{Run: 2, ItemKey: "259", Status: SubRunSpawned}}}
	}
	// 已恢复 running（重试行在历史上，但不是现势挂起）。
	running := RunRecord{Run: 2, Workflow: "wf", ParentRun: 1, Phase: "Executing", Status: RunRunning,
		History: []HistoryRow{{On: EdgeServiceRetry, At: stampNano(now.Add(-30 * time.Minute))}}}
	runs.mu.Lock()
	runs.ring = []RunRecord{newParent(), running}
	runs.mu.Unlock()
	runs.Advance()
	if got := runs.State().Runs[0]; got.Status == RunFailed {
		t.Fatalf("子 run 已恢复 running 不应触发父失败: %+v", got)
	}

	// 现势挂起但重试未超预算。
	young := RunRecord{Run: 2, Workflow: "wf", ParentRun: 1, Phase: "Executing", Status: RunSuspended, SuspendWhy: SuspendService,
		History: []HistoryRow{{On: EdgeServiceRetry, At: stampNano(now.Add(-5 * time.Minute))}}}
	runs.mu.Lock()
	runs.ring = []RunRecord{newParent(), young}
	runs.mu.Unlock()
	runs.Advance()
	if got := runs.State().Runs[0]; got.Status == RunFailed {
		t.Fatalf("未超 20min 预算不应触发父失败: %+v", got)
	}
}
