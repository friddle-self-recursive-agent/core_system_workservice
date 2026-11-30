// merge127_test.go —— issue #127：合并报告把 inner 无回执与代码修复失败分开计数。
package approvaldiff

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// merge127Runs join 快照桩（零现查——快照命中即走 #32 零 State 路径）。
type merge127Runs struct{ snap workflow.ChildOutcomeSnapshot }

func (s *merge127Runs) State() workflow.RunState { return workflow.RunState{} }
func (s *merge127Runs) JoinSnapshotOf(int64) (workflow.ChildOutcomeSnapshot, bool) {
	return s.snap, true
}

func TestMerge127FailureClassificationFromSnapshot(t *testing.T) {
	runner := &Runner{Runs: &merge127Runs{snap: workflow.ChildOutcomeSnapshot{
		ParentRun: 77,
		Children: []workflow.ChildOutcome{
			{Run: 1, Status: workflow.SubRunFailed, Phase: "Executing", Summary: "inner 执行挂起超限（LLM 调用无回执）", InnerNoReply: true},
			{Run: 2, Status: workflow.SubRunFailed, Phase: "Executing", Summary: "go build 失败：语法错误"},
			{Run: 3, Status: workflow.SubRunConverged, Phase: "Reporting", Decision: "done"},
		},
	}}}
	children, ok := runner.childOutcomesFromSnapshot(77)
	if !ok {
		t.Fatal("join 快照应命中")
	}
	lines := strings.Split(strings.TrimSpace(children), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], "status=failed") || !strings.HasSuffix(lines[0], innerNoReplyTag) {
		t.Fatalf("inner 无回执失败应带分类标记，得 %q", lines)
	}
	if strings.Contains(lines[1], innerNoReplyTag) {
		t.Fatalf("代码修复失败不应带 inner 标记，得 %q", lines[1])
	}
	innerNoReply, codeFail := countChildFailures(children)
	if innerNoReply != 1 || codeFail != 1 {
		t.Fatalf("失败分类应 inner=1/code=1，得 inner=%d code=%d（%q）", innerNoReply, codeFail, children)
	}
}

func TestMerge127CountChildFailuresPure(t *testing.T) {
	children := "run1 status=failed phase=Executing note=x " + innerNoReplyTag + "\n" +
		"run2 status=failed phase=Executing note=y\n" +
		"run3 status=failed phase=Executing note=z " + innerNoReplyTag + "\n" +
		"run4 status=converged phase=Reporting note=done\n"
	innerNoReply, codeFail := countChildFailures(children)
	if innerNoReply != 2 || codeFail != 1 {
		t.Fatalf("分类计数应 inner=2/code=1，得 inner=%d code=%d", innerNoReply, codeFail)
	}
	if got := convergedFixChains(children); len(got) != 1 || got[0] != "run4" {
		t.Fatalf("失败分类标记不应误伤发版判据，得 %+v", got)
	}
}
