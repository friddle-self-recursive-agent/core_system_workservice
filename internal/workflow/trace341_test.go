// trace341_test.go —— issue #341 commit 上卷锚：service 桥在嵌套 dev-flow 子 run 登记的
// 分支 commit 必须沿 SubRuns 归属链上卷到 fanout 子 run 与批次父 run——否则链锚
// Relations.Commits 恒空（chainsWithCommits→HasCommits 读 fanout 子 run），release 词
// 永不发出、repo-push 不可达，本地 commit 搁浅、judge 误标 zero-commit-gap（run
// 28720/28721 活体实证）。锚：①上卷后祖先链 HasCommits 全真；②按 sha 幂等零重复；
// ③无祖先链=与 RecordCommits 同词形（不上卷不外溢）；④持久化恢复后祖先仍在册。
package workflow

import (
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
)

// seedRollupChain341 种三层链：批次父 A → fanout 子 B(itemKey=331) → dev-flow 嵌套子 C。
func seedRollupChain341(t *testing.T, runs *RunLog) (a, b, c int64) {
	t.Helper()
	out := runs.StartRunOutcome(TriggerRecord{Seq: 1, Type: "TimerTick", Route: "workflows/gh-issue-trigger",
		Involved: "Workflow/global/gh-issue-trigger", ReceivedAt: time.Now()},
		ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/gh-issue-trigger"})
	if !out.Accepted {
		t.Fatalf("父 run 受理失败: %+v", out)
	}
	a = out.RunID
	outB := runs.StartRunOutcome(TriggerRecord{Seq: 2, Type: "sub:plan-item", Route: "workflows/gh-issue-trigger",
		Involved: "Repository/global/core_system_workservice#331", ParentRun: a, ReceivedAt: time.Now()},
		ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/gh-issue-trigger"})
	if !outB.Accepted {
		t.Fatalf("fanout 子 run 受理失败: %+v", outB)
	}
	b = outB.RunID
	outC := runs.StartRunOutcome(TriggerRecord{Seq: 3, Type: "sub:dev-execute", Route: "workflows/builtin-devops-core",
		Involved: "Repository/global/core_system_workservice#331", ParentRun: b, ReceivedAt: time.Now()},
		ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/builtin-devops-core"})
	if !outC.Accepted {
		t.Fatalf("dev-flow 嵌套子 run 受理失败: %+v", outC)
	}
	c = outC.RunID
	runs.AttachSubRuns(a, []SubRunRef{{Run: b, ItemKey: "331", Status: SubRunSpawned}})
	runs.AttachSubRuns(b, []SubRunRef{{Run: c, ItemKey: "ref-dev-flow", Status: SubRunSpawned}})
	return a, b, c
}

// 锚①+②：嵌套子 run 登记的 commit 上卷祖先链（B/A HasCommits 全真）；重复登记按 sha 幂等。
func TestRecordCommitsRollupAncestors341(t *testing.T) {
	runs := NewRunLog(nil)
	a, b, c := seedRollupChain341(t, runs)
	cref := RunCommitRef{SHA: "3a6d5a93feed3410", Repo: "core_system_workservice", Branch: "agent/issue-331",
		Message: "fix(workflow): service 会话 transcript 落稿", Files: []string{"cmd/cored/service_bridge.go"}}
	if !runs.RecordCommitsRollup(c, []RunCommitRef{cref}) {
		t.Fatal("RecordCommitsRollup 应返回 true")
	}
	for _, id := range []int64{a, b, c} {
		if !runs.HasCommits(id) {
			t.Fatalf("上卷后祖先链 run%d 应在册 commit（HasCommits=true）", id)
		}
	}
	// 幂等：重复登记（service 桥重入/repo-push 批次补登）零重复行。
	if runs.RecordCommitsRollup(c, []RunCommitRef{cref}) {
		t.Fatal("全量幂等命中应返回 false")
	}
	st := runs.State()
	for _, id := range []int64{a, b, c} {
		n := 0
		for _, rr := range st.Runs {
			if rr.Run == id {
				n = len(rr.Relations.Commits)
			}
		}
		if n != 1 {
			t.Fatalf("run%d commit 应幂等去重为 1 行，得 %d", id, n)
		}
	}
}

// 锚③：无祖先（裸 run）上卷=只落自身，不外溢不误挂他人链。
func TestRecordCommitsRollupLeafOnly341(t *testing.T) {
	runs := NewRunLog(nil)
	a, _, c := seedRollupChain341(t, runs)
	out := runs.StartRunOutcome(TriggerRecord{Seq: 9, Type: "TimerTick", Route: "workflows/dev-delivery",
		Involved: "Workflow/global/dev-delivery", ReceivedAt: time.Now()},
		ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-delivery"})
	if !out.Accepted {
		t.Fatalf("裸 run 受理失败: %+v", out)
	}
	runs.RecordCommitsRollup(out.RunID, []RunCommitRef{{SHA: "beef34100000aaa", Branch: "agent/issue-341"}})
	if !runs.HasCommits(out.RunID) {
		t.Fatal("裸 run 自身应在册")
	}
	if runs.HasCommits(a) {
		t.Fatal("无祖先链的登记不得外溢到他人 run")
	}
	for _, rr := range runs.State().Runs {
		if rr.Run == a && len(rr.Relations.Commits) != 0 {
			t.Fatal("无祖先链的登记不得外溢到他人 run（Relations.Commits 非空）")
		}
	}
	_ = c
}

// 锚④：store 恢复后上卷结果仍在册（写穿透随 run 行持久化）。
func TestRecordCommitsRollupPersists341(t *testing.T) {
	store, err := runtimestore.Open("sqlite", t.TempDir()+"/rt341.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	runs := NewRunLog(&RunOptions{Store: store})
	a, b, c := seedRollupChain341(t, runs)
	runs.RecordCommitsRollup(c, []RunCommitRef{{SHA: "c0ffee34100000", Branch: "agent/issue-331"}})
	reloaded := NewRunLog(&RunOptions{Store: store})
	for _, id := range []int64{a, b, c} {
		if !reloaded.HasCommits(id) {
			t.Fatalf("恢复后 run%d commit 关联应仍在册", id)
		}
	}
}
