// verifystorm429_test.go —— issue #429 回归：verify 熔断闸。
//   - 同 issue verify 硬闸拒绝三败（failed 零提交、判词 verify-blocked/retry-develop）
//     计数 ≥3 → fix 机械改 defer（理由固化 [verify-storm-breaker] + needs-friddle + 建议人工拆分）；
//   - 计数持久化（inneragent-verify-breaker-ledger 账留痕，跨 guard 调用累积；按 run 幂等）；
//   - 成功落码（关联 commit 在案）→ 计数清零，旧失败不拖累（清零水位后新失败重新起算）；
//   - <3 败零熔断；无 verify 判词的失败不计；label 通路缺席只留缺口日志不阻断。
package approvaldiff

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// verifyBlockedRun 构造一条 verify 硬闸拒绝失败链（#429 词形——history 边词 verify-blocked）。
func verifyBlockedRun(n int64, key string) workflow.RunRecord {
	return workflow.RunRecord{
		Run: n, Involved: "Repository/global/core_system_workservice#" + key, Status: workflow.RunFailed,
		History: []workflow.HistoryRow{{From: "Verifying", To: "Verifying", On: "verify-blocked"}},
	}
}

func Test429BreakerTripsAtThreeFails(t *testing.T) {
	repo := newMemPlanRepo()
	r := &Runner{G: &Generator{Repo: repo, Logf: func(string, ...any) {}}, Repo: repo,
		Runs: &stubRuns40{runs: []workflow.RunRecord{
			verifyBlockedRun(30647, "426"), verifyBlockedRun(30660, "426"), verifyBlockedRun(30698, "426"),
		}}}
	run := workflow.RunRecord{Run: 30700, Involved: "Workflow/global/gh-issue-trigger"}
	items := []planItem{{Key: "426", Action: "fix", Reason: "judge 判 fix", Involved: "Repository/global/core_system_workservice#426"}}
	if n := r.guardVerifyStormBreaker(context.Background(), run, items, "core_system_workservice"); n != 1 {
		t.Fatalf("三败应熔断 1 项: n=%d", n)
	}
	it := items[0]
	if it.Action != "defer" {
		t.Fatalf("熔断应改 defer: %+v", it)
	}
	for _, want := range []string{verifyStormBreakerMarker, "needs-friddle", "拆分", "run30647", "run30698", "已实证"} {
		if !strings.Contains(it.Reason, want) {
			t.Fatalf("熔断理由缺词形 %q: %s", want, it.Reason)
		}
	}
	// 计数持久化：账文档在案且 verifyFailCount=3、runs 留痕。
	obj, err := repo.Get(context.Background(), "DocumentDiff", "global",
		"inneragent-verify-breaker-ledger-repository-global-core-system-workservice-426-426")
	if err != nil || !strings.Contains(string(obj.Content), "verifyFailCount: 3") ||
		!strings.Contains(string(obj.Content), "- run30647") {
		t.Fatalf("熔断账留痕不达: err=%v content=%+v", err, obj)
	}
	// 幂等：同一批重放（同 run 残骸）不再叠加计数；已 defer 的熔断项不再重复改写理由。
	reason := it.Reason
	if n := r.guardVerifyStormBreaker(context.Background(), run, items, "core_system_workservice"); n != 0 || items[0].Reason != reason {
		t.Fatalf("熔断应幂等: n=%d", n)
	}
}

func Test429BelowThresholdAndNonVerifyFails(t *testing.T) {
	repo := newMemPlanRepo()
	r := &Runner{G: &Generator{Repo: repo, Logf: func(string, ...any) {}}, Repo: repo,
		Runs: &stubRuns40{runs: []workflow.RunRecord{
			verifyBlockedRun(1, "426"), verifyBlockedRun(2, "426"), // 两败——不足阈值
			{Run: 3, Involved: "Repository/global/core_system_workservice#426", Status: workflow.RunFailed, // 无 verify 判词——不计
				History: []workflow.HistoryRow{{On: "converged"}}},
			{Run: 4, Involved: "Repository/global/core_system_workservice#426", Status: workflow.RunFailed, // 判词在节点不在边——同收
				NodeVerdicts: []workflow.NodeVerdict{{Word: "retry-develop"}}},
		}}}
	run := workflow.RunRecord{Run: 10, Involved: "Workflow/global/gh-issue-trigger"}
	items := []planItem{{Key: "426", Action: "fix", Involved: "Repository/global/core_system_workservice#426"}}
	// 两败(边词) + 一败(节点判词) = 3 → 熔断；无判词失败不计入。
	if n := r.guardVerifyStormBreaker(context.Background(), run, items, "core_system_workservice"); n != 1 {
		t.Fatalf("3 条 verify 拒绝失败（含节点判词词形）应熔断: n=%d", n)
	}
}

func Test429ResetOnSuccessfulLanding(t *testing.T) {
	repo := newMemPlanRepo()
	r := &Runner{G: &Generator{Repo: repo, Logf: func(string, ...any) {}}, Repo: repo}
	run := workflow.RunRecord{Run: 30710, Involved: "Workflow/global/gh-issue-trigger"}
	item := planItem{Key: "426", Action: "fix", Involved: "Repository/global/core_system_workservice#426"}
	// 第一拍：三败 → 熔断计数 3。
	r.Runs = &stubRuns40{runs: []workflow.RunRecord{verifyBlockedRun(30647, "426"), verifyBlockedRun(30660, "426"), verifyBlockedRun(30698, "426")}}
	if n := r.guardVerifyStormBreaker(context.Background(), run, []planItem{item}, "core_system_workservice"); n != 1 {
		t.Fatalf("三败应熔断: n=%d", n)
	}
	// 第二拍：该 issue 落码成功（run30705 携 commit）→ 计数清零，旧失败不再熔断。
	r.Runs = &stubRuns40{runs: []workflow.RunRecord{
		verifyBlockedRun(30647, "426"), verifyBlockedRun(30660, "426"), verifyBlockedRun(30698, "426"),
		{Run: 30705, Involved: "Repository/global/core_system_workservice#426", Status: "converged",
			Relations: workflow.RunRelations{Commits: []workflow.RunCommitRef{{SHA: "abc1234"}}}},
	}}
	if n := r.guardVerifyStormBreaker(context.Background(), run, []planItem{item}, "core_system_workservice"); n != 0 {
		t.Fatalf("成功落码后旧失败不应再熔断: n=%d", n)
	}
	obj, _ := repo.Get(context.Background(), "DocumentDiff", "global",
		"inneragent-verify-breaker-ledger-repository-global-core-system-workservice-426-426")
	if obj == nil || !strings.Contains(string(obj.Content), "verifyFailCount: 0") {
		t.Fatalf("清零应落账留痕: %+v", obj)
	}
	// 第三拍：清零水位后的**新**失败 run30711/30712（>落码 run30705）重新起算——2 条 <3 不熔断。
	r.Runs = &stubRuns40{runs: []workflow.RunRecord{
		verifyBlockedRun(30647, "426"), verifyBlockedRun(30698, "426"),
		{Run: 30705, Involved: "Repository/global/core_system_workservice#426", Status: "converged",
			Relations: workflow.RunRelations{Commits: []workflow.RunCommitRef{{SHA: "abc1234"}}}},
		verifyBlockedRun(30711, "426"), verifyBlockedRun(30712, "426"),
	}}
	if n := r.guardVerifyStormBreaker(context.Background(), run, []planItem{item}, "core_system_workservice"); n != 0 {
		t.Fatalf("清零后 2 条新失败不应熔断: n=%d", n)
	}
	// 第四拍：再添一条新失败（30713）= 清零后三败 → 再熔断（循环从零起算）。
	r.Runs = &stubRuns40{runs: append(r.Runs.(*stubRuns40).runs, verifyBlockedRun(30713, "426"))}
	if n := r.guardVerifyStormBreaker(context.Background(), run, []planItem{item}, "core_system_workservice"); n != 1 {
		t.Fatalf("清零后三败应再熔断: n=%d", n)
	}
}

func Test429NilRunsHonestDegradation(t *testing.T) {
	repo := newMemPlanRepo()
	r := &Runner{G: &Generator{Repo: repo, Logf: func(string, ...any) {}}, Repo: repo}
	run := workflow.RunRecord{Run: 1, Involved: "Workflow/global/gh-issue-trigger"}
	items := []planItem{{Key: "426", Action: "fix", Involved: "Repository/global/core_system_workservice#426"}}
	if n := r.guardVerifyStormBreaker(context.Background(), run, items, "core_system_workservice"); n != 0 || items[0].Action != "fix" {
		t.Fatalf("runs 读面缺席应零作用（诚实降级）: n=%d items=%+v", n, items)
	}
}
