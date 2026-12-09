// deferescalate413_test.go —— issue #413 第 2(b) 回归：同单 defer≥2 自动升级（换策略重入）。
//   - 账面计数 <2 → 零升级（滤重 defer 原样保留）；
//   - 计数 ≥2 且理由带 [zero-commit-gap] → 机械改 fix + [defer-escalate] 词形 + 账留痕；
//   - 在途/handled 类 defer（无滤重词形）不升级；升级幂等（不叠加词形）。
package approvaldiff

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func escalateTestRunner(repo repository.Repository, runID int64) (*Runner, workflow.RunRecord) {
	r := &Runner{G: &Generator{Repo: repo, Logf: func(string, ...any) {}}, Repo: repo}
	run := workflow.RunRecord{Run: runID, Workflow: "gh-issue-trigger", Involved: "Workflow/global/gh-issue-trigger"}
	return r, run
}

func bumpLedgerN(t *testing.T, repo repository.Repository, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		r, run := escalateTestRunner(repo, int64(41300+i))
		run.Involved = "Repository/global/core_system_workservice#413" // 账键按子链锚词形
		item := &planItem{Key: "413", Action: "defer", Reason: "在途收敛"}
		item.Involved = "Repository/global/core_system_workservice#413"
		if got := r.deferLedgerBump(context.Background(), run, item); got != i+1 {
			t.Fatalf("账 +1: got=%d want=%d", got, i+1)
		}
	}
}

func TestDeferEscalationBelowThresholdNoop(t *testing.T) {
	repo := newMemPlanRepo()
	bumpLedgerN(t, repo, 1) // 仅 1 拍搁置
	r, run := escalateTestRunner(repo, 41399)
	items := []planItem{{Key: "413", Action: "defer",
		Reason:   "judge 已收敛稿未落码滤重：issue #413 近期修复链已 converged 但零 commit（run9(zero-commit-gap)）——[zero-commit-gap] 不重复下发",
		Involved: "Repository/global/core_system_workservice#413"}}
	if n := r.guardDeferEscalation(context.Background(), run, items, "core_system_workservice"); n != 0 {
		t.Fatalf("计数<2 不应升级: n=%d", n)
	}
	if items[0].Action != "defer" {
		t.Fatalf("零升级项应保持 defer: %+v", items[0])
	}
}

func TestDeferEscalationUpgradesRepeatedGap(t *testing.T) {
	repo := newMemPlanRepo()
	bumpLedgerN(t, repo, 2) // 两拍搁置在账
	r, run := escalateTestRunner(repo, 41399)
	items := []planItem{{Key: "413", Action: "defer",
		Reason:   "judge 已收敛稿未落码滤重：issue #413 近期修复链已 converged 但零 commit（run9(zero-commit-gap)）——[zero-commit-gap] 不重复下发",
		Involved: "Repository/global/core_system_workservice#413"}}
	if n := r.guardDeferEscalation(context.Background(), run, items, "core_system_workservice"); n != 1 {
		t.Fatalf("计数≥2 应升级 1 项: n=%d", n)
	}
	it := items[0]
	if it.Action != "fix" || !strings.Contains(it.Reason, deferEscalateMarker) ||
		!strings.Contains(it.Reason, "deferCount=2") {
		t.Fatalf("升级词形不符: action=%s reason=%s", it.Action, it.Reason)
	}
	// 账文档留 escalated 行（issue 状态记录双面可见）
	obj, err := repo.Get(context.Background(), "DocumentDiff", "global",
		"inneragent-defer-ledger-repository-global-core-system-workservice-413-413")
	if err != nil || !strings.Contains(string(obj.Content), "escalated: run41399") {
		t.Fatalf("升级留痕未落账: err=%v", err)
	}
	// 幂等：已带升级词形的项不重复改写
	reason := it.Reason
	if n := r.guardDeferEscalation(context.Background(), run, items, "core_system_workservice"); n != 0 ||
		items[0].Reason != reason {
		t.Fatalf("升级应幂等: n=%d", n)
	}
}

func TestDeferEscalationSkipsNonGapDefers(t *testing.T) {
	repo := newMemPlanRepo()
	bumpLedgerN(t, repo, 3)
	r, run := escalateTestRunner(repo, 41399)
	items := []planItem{{Key: "413", Action: "defer", Reason: "judge 在途滤重 / defer(在途)",
		Involved: "Repository/global/core_system_workservice#413"}}
	if n := r.guardDeferEscalation(context.Background(), run, items, "core_system_workservice"); n != 0 {
		t.Fatalf("在途类 defer 不应升级: n=%d", n)
	}
	if items[0].Action != "defer" {
		t.Fatalf("在途 defer 应保持原样: %+v", items[0])
	}
}
