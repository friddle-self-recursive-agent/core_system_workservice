// zerocommit330_test.go —— 计划期「已收敛稿未落码」去重验收（issue #330 判据③补半边）：
//   - 窗口内 converged 零 commit 的 issue 锚 run 算未落码在途（#319×3/#318×4 重消费病灶）；
//   - judge 判 fix 机械收敛 defer，理由固化 [zero-commit-gap] 词形；
//   - 有 commit 佐证/超窗/failed/无 issue 锚零作用——重入纪律（前链 failed/超时放行）不破。
package approvaldiff

import (
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func Test330ZeroCommitReentryAnchors(t *testing.T) {
	now := time.Now()
	r := &Runner{Runs: &stubRuns40{runs: []workflow.RunRecord{
		{Run: 500, Involved: "Repository/global/repo#319", Status: "converged", StartedAt: now.Add(-5 * time.Minute)},                              // 窗内零 commit → 拦
		{Run: 501, Involved: "Repository/global/repo#301", Status: "converged", StartedAt: now.Add(-5 * time.Minute), Relations: workflow.RunRelations{Commits: []workflow.RunCommitRef{{SHA: "abc"}}}}, // 有 commit → 不拦
		{Run: 502, Involved: "Repository/global/repo#318", Status: "converged", StartedAt: now.Add(-2 * time.Hour)},                                // 超窗 → 不拦
		{Run: 503, Involved: "Repository/global/repo#324", Status: "failed", StartedAt: now.Add(-5 * time.Minute)},                                 // failed 让位重发 → 不拦
		{Run: 504, Involved: "Workflow/global/gh-issue-trigger", Status: "converged", StartedAt: now.Add(-5 * time.Minute)},                        // 无 issue 锚 → 不拦
	}}}
	got := zeroCommitReentryAnchors(r.Runs, now)
	if len(got["319"]) != 1 || !strings.Contains(got["319"][0], "zero-commit-gap") {
		t.Fatalf("#319 应被未落码滤重拦下（锚=%v）", got["319"])
	}
	for _, k := range []string{"301", "318", "324"} {
		if len(got[k]) != 0 {
			t.Fatalf("#%s 不应拦（有 commit/超窗/failed）: %v", k, got[k])
		}
	}
	var nilRuns ChildRunReader
	if len(zeroCommitReentryAnchors(nilRuns, now)) != 0 {
		t.Fatal("nil 读面应空集（诚实降级）")
	}
}

func Test330GuardZeroCommitReentry(t *testing.T) {
	anchors := map[string][]string{"319": {"run500(zero-commit-gap)"}}
	items := []planItem{
		{Key: "319", Action: "fix", Reason: "仍未修复"},
		{Key: "404", Action: "fix"},
		{Key: "319", Action: "defer"},
	}
	if n := guardZeroCommitReentry(items, anchors); n != 1 {
		t.Fatalf("应收敛 1 项，得 %d", n)
	}
	if items[0].Action != "defer" || !strings.Contains(items[0].Reason, "[zero-commit-gap]") || !strings.Contains(items[0].Reason, "已收敛稿未落码") {
		t.Fatalf("命中项应 defer 且固化缺口词形: %+v", items[0])
	}
	if items[1].Action != "fix" || items[2].Action != "defer" {
		t.Fatalf("无锚项/已 defer 项不应被改: %+v %+v", items[1], items[2])
	}
}
