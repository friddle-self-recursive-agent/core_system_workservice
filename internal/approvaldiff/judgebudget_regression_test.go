// judgebudget_regression_test.go —— batch-judge-regression 修复验收：
// ① judge 总预算必须覆盖 chat 独立预算（#413 600s 放宽不再被外层 300s 截断——prod run
//   30362 实证「judge 总预算先到点」两拍连败）；
// ② judge 判据读面 runsBoundedOrEmpty：实现 StateBounded 的 runs 拿不到锁=空快照诚实
//   降级（不再无限期等锁——prod run 30341/30455 handling-statuses 37min 无 done 实证）；
//   未实现=既有 State() 零翻转。
package approvaldiff

import (
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// TestJudgeTotalBudgetCoversChat judge 总预算 ≥ 各前置段预算+chat 预算（chat 派生 ctx
// 不再被外层提前掐死）。
func TestJudgeTotalBudgetCoversChat(t *testing.T) {
	r := &Runner{}
	total := r.judgeTotalBudget()
	if total < r.chatBudget()+r.issueFetchBudget()+r.handlingStatusBudget() {
		t.Fatalf("judge 总预算 %s 未覆盖 chat+%s+%s（#413 放宽被截断的回归）",
			total, r.issueFetchBudget(), r.handlingStatusBudget())
	}
	// 显式配置同样成立（大 chat 预算不再被外层常量截断）。
	r2 := &Runner{ChatTimeout: 15 * time.Minute, IssueFetchTimeout: time.Minute, HandlingStatusTimeout: time.Minute}
	if r2.judgeTotalBudget() < r2.chatBudget() {
		t.Fatalf("显式 15m chat 预算下总预算 %s 仍截断 chat", r2.judgeTotalBudget())
	}
}

// stubRuns 仅实现 ChildRunReader（未实现 StateBounded）——零翻转路径。
type stubRuns struct{ st workflow.RunState }

func (s *stubRuns) State() workflow.RunState { return s.st }

func (s *stubRuns) JoinSnapshotOf(int64) (workflow.ChildOutcomeSnapshot, bool) { return workflow.ChildOutcomeSnapshot{}, false }

// slowRuns 实现 StateBounded 但总是超时——降级路径。
type slowRuns struct{ st workflow.RunState }

func (s *slowRuns) State() workflow.RunState { return s.st }

func (s *slowRuns) JoinSnapshotOf(int64) (workflow.ChildOutcomeSnapshot, bool) { return workflow.ChildOutcomeSnapshot{}, false }

func (s *slowRuns) StateBounded(time.Duration) (workflow.RunState, bool) {
	return workflow.RunState{}, false
}

// TestRunsBoundedOrEmptyFallback 有界读降级/零翻转两面。
func TestRunsBoundedOrEmptyFallback(t *testing.T) {
	st := workflow.RunState{Runs: []workflow.RunRecord{{Run: 7, Status: "running"}}}
	// 零翻转：未实现 StateBounded=既有 State() 读。
	if got := runsBoundedOrEmpty(&stubRuns{st}); len(got.Runs) != 1 || got.Runs[0].Run != 7 {
		t.Fatalf("零翻转路径应返回原快照，得 %+v", got)
	}
	// 降级：拿不到锁=空快照（判据缺席不冒充已查，不无限等锁）。
	if got := runsBoundedOrEmpty(&slowRuns{st}); len(got.Runs) != 0 {
		t.Fatalf("拿不到锁应降级空快照，得 %+v", got)
	}
}
