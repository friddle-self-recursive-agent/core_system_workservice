// parentbatch227_test.go —— issue #227 验收：同一批 issue 双入口不再双父 run。
//
// 判别器（对齐 issue 验收「连续两个入口触发，只有 1 个父 run + 1 套子链」）：
//   - 同 workflow + 同仓库 + 窗口内第二入口 → 只有 1 个父 run，父 run history 落 batch-join；
//   - timer 入口（involved 无仓库锚）同样 join 窗口内在途父 run；
//   - 异仓库/窗口外/子 run/关断窗口 → 不拦（既有行为面不翻转）；
//   - BatchFingerprint=issue 集合排序去重 hash（同批一眼可对账）。
package workflow

import (
	"strings"
	"testing"
	"time"
)

func parentBatchRec(typ, dedup, involved string, at time.Time) TriggerRecord {
	return TriggerRecord{
		Seq: 1, Type: typ, DedupKey: dedup, Involved: involved,
		ReceivedAt: at, Route: "workflows/gh-issue-trigger", Owner: "global",
	}
}

func Test227SecondEntryJoinsInFlightParent(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	t0 := time.Date(2026, 12, 1, 13, 21, 45, 0, time.UTC)
	r.StartRun(parentBatchRec("GhIssueEvent", "gh-issue:core_system_workservice:221",
		"Repository/global/core_system_workservice#221", t0), ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})
	// 第二个入口：同批另一 issue 事件，1 秒后到点（旧实现会起第二父 run 945/946）。
	r.StartRun(parentBatchRec("GhIssueEvent", "gh-issue:core_system_workservice:222",
		"Repository/global/core_system_workservice#222", t0.Add(time.Second)), ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})

	st := r.State()
	if len(st.Runs) != 1 || st.Started != 1 {
		t.Fatalf("双入口应只落 1 个父 run：runs=%d started=%d", len(st.Runs), st.Started)
	}
	if st.BatchJoined != 1 {
		t.Fatalf("第二入口应计 batch join=1：got %d", st.BatchJoined)
	}
	run := st.Runs[0]
	if len(run.History) == 0 || run.History[len(run.History)-1].On != EdgeBatchJoin {
		t.Fatalf("父 run 应落 batch-join 注释：%+v", run.History)
	}
	note := run.History[len(run.History)-1].Note
	if !strings.Contains(note, "gh-issue:core_system_workservice:222") || !strings.Contains(note, "#222") {
		t.Fatalf("join 注释应带第二入口事件与锚：%q", note)
	}
}

func Test227TimerEntryJoinsRepoParent(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	t0 := time.Date(2026, 12, 1, 13, 21, 45, 0, time.UTC)
	r.StartRun(parentBatchRec("GhIssueEvent", "gh-issue:core_system_workservice:221",
		"Repository/global/core_system_workservice#221", t0), ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})
	// timer resync 入口 involved=Workflow 锚（无仓库）——按窗口内在途父 run join。
	r.StartRun(parentBatchRec("ReconcileTick", "timer:gh-issue-trigger:1h",
		"Workflow/global/gh-issue-trigger", t0.Add(2*time.Minute)), ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})

	st := r.State()
	if len(st.Runs) != 1 || st.BatchJoined != 1 {
		t.Fatalf("timer 入口应 join 在途父 run：runs=%d joined=%d", len(st.Runs), st.BatchJoined)
	}
}

func Test227DifferentRepoAndExpiredWindowDoNotJoin(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	t0 := time.Date(2026, 12, 1, 13, 21, 45, 0, time.UTC)
	r.StartRun(parentBatchRec("GhIssueEvent", "gh-issue:repo-a:1",
		"Repository/global/repo-a#1", t0), ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})
	r.StartRun(parentBatchRec("GhIssueEvent", "gh-issue:repo-b:2",
		"Repository/global/repo-b#2", t0.Add(time.Second)), ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})
	if st := r.State(); len(st.Runs) != 2 || st.BatchJoined != 0 {
		t.Fatalf("异仓库不应 join：runs=%d joined=%d", len(st.Runs), st.BatchJoined)
	}

	r2 := NewRunLog(&RunOptions{})
	r2.StartRun(parentBatchRec("GhIssueEvent", "gh-issue:repo-a:1",
		"Repository/global/repo-a#1", t0), ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})
	r2.StartRun(parentBatchRec("GhIssueEvent", "gh-issue:repo-a:3",
		"Repository/global/repo-a#3", t0.Add(11*time.Minute)), ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})
	if st := r2.State(); len(st.Runs) != 2 || st.BatchJoined != 0 {
		t.Fatalf("窗口外不应 join（下一批）：runs=%d joined=%d", len(st.Runs), st.BatchJoined)
	}
}

func Test227ChildAndDisabledWindowDoNotJoin(t *testing.T) {
	r := NewRunLog(&RunOptions{})
	t0 := time.Date(2026, 12, 1, 13, 21, 45, 0, time.UTC)
	r.StartRun(parentBatchRec("GhIssueEvent", "gh-issue:repo-a:1",
		"Repository/global/repo-a#1", t0), ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})
	child := parentBatchRec("sub:plan-item", "fanout:1:1", "Repository/global/repo-a#1", t0.Add(time.Second))
	child.ParentRun = 1
	r.StartRun(child, ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})
	if st := r.State(); len(st.Runs) != 2 || st.BatchJoined != 0 {
		t.Fatalf("子 run 不参与父 run join：runs=%d joined=%d", len(st.Runs), st.BatchJoined)
	}

	off := NewRunLog(&RunOptions{ParentDedupWindow: -1})
	off.StartRun(parentBatchRec("GhIssueEvent", "gh-issue:repo-a:1",
		"Repository/global/repo-a#1", t0), ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})
	off.StartRun(parentBatchRec("GhIssueEvent", "gh-issue:repo-a:2",
		"Repository/global/repo-a#2", t0.Add(time.Second)), ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})
	if st := off.State(); len(st.Runs) != 2 || st.BatchJoined != 0 {
		t.Fatalf("负值窗口=关断，不应 join：runs=%d joined=%d", len(st.Runs), st.BatchJoined)
	}
}

func Test227BatchFingerprintStableAndProjected(t *testing.T) {
	a := IssueSetFingerprint([]string{"222", "221", "221", " 220 "})
	b := IssueSetFingerprint([]string{"220", "222", "221"})
	if a == "" || a != b {
		t.Fatalf("issue 集合指纹应排序去重后稳定：a=%q b=%q", a, b)
	}
	if got := IssueSetFingerprint([]string{"223"}); got == a {
		t.Fatalf("异集合指纹不应相同：%q", got)
	}
	if IssueSetFingerprint(nil) != "" {
		t.Fatal("空集指纹应为空串（诚实缺席）")
	}

	r := NewRunLog(&RunOptions{})
	t0 := time.Date(2026, 12, 1, 13, 21, 45, 0, time.UTC)
	r.StartRun(parentBatchRec("GhIssueEvent", "gh-issue:repo-a:1",
		"Repository/global/repo-a#1", t0), ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})
	if !r.SetBatchFingerprint(1, a) {
		t.Fatal("在环 run 应可回填批次指纹")
	}
	if !r.SetBatchFingerprint(1, a) {
		t.Fatal("同指纹重复回填应幂等")
	}
	if r.SetBatchFingerprint(99, a) {
		t.Fatal("不在环 run 回填应 false（诚实缺席）")
	}
	if r.SetBatchFingerprint(1, "") {
		t.Fatal("空指纹应拒绝")
	}
	st := r.State()
	if len(st.Runs) != 1 || st.Runs[0].BatchFingerprint != a {
		t.Fatalf("父 run 投影应带批次指纹：%+v", st.Runs)
	}
}
