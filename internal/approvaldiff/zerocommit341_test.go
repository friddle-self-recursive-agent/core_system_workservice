// zerocommit341_test.go —— issue #341 发版判据读面锚：commit 上卷后，chainsWithCommits
// 的链锚（fanout 子 run）必须认嵌套子 run 登记的分支 commit——否则 converged 链恒被
// 剔出 release 证据（run 28720/28721 zero-commit-gap 误滤重，repo-push 不可达）。
package approvaldiff

import (
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestChainsWithCommitsAcceptsRolledUpAncestor341(t *testing.T) {
	runs := workflow.NewRunLog(nil)
	outA := runs.StartRunOutcome(workflow.TriggerRecord{Seq: 1, Type: "TimerTick",
		Route: "workflows/gh-issue-trigger", Involved: "Workflow/global/gh-issue-trigger", ReceivedAt: time.Now()},
		workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/gh-issue-trigger"})
	outB := runs.StartRunOutcome(workflow.TriggerRecord{Seq: 2, Type: "sub:plan-item",
		Route: "workflows/gh-issue-trigger", Involved: "Repository/global/core_system_workservice#331",
		ParentRun: outA.RunID, ReceivedAt: time.Now()},
		workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/gh-issue-trigger"})
	outC := runs.StartRunOutcome(workflow.TriggerRecord{Seq: 3, Type: "sub:dev-execute",
		Route: "workflows/builtin-devops-core", Involved: "Repository/global/core_system_workservice#331",
		ParentRun: outB.RunID, ReceivedAt: time.Now()},
		workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/builtin-devops-core"})
	runs.AttachSubRuns(outA.RunID, []workflow.SubRunRef{{Run: outB.RunID, ItemKey: "331", Status: workflow.SubRunSpawned}})
	runs.AttachSubRuns(outB.RunID, []workflow.SubRunRef{{Run: outC.RunID, ItemKey: "ref-dev-flow", Status: workflow.SubRunSpawned}})
	// service 桥只把 commit 挂在最深嵌套子 run（C）——上卷后链锚 B 必须可读。
	runs.RecordCommitsRollup(outC.RunID, []workflow.RunCommitRef{{SHA: "3a6d5a93feed341", Branch: "agent/issue-331"}})
	r := &Runner{Runs: runs}
	ok, zero := r.chainsWithCommits([]string{"run" + itoa341(outB.RunID)})
	if len(ok) != 1 || len(zero) != 0 {
		t.Fatalf("上卷后的 converged 链应计入 release 证据（ok=%v zero=%v）", ok, zero)
	}
}

func itoa341(n int64) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
