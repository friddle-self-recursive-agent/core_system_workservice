// issue219_plan_key_test.go —— #219 回归：batch-judge 计划 key 乱码 + 孤儿失败 run 误标
// failed-chain。
//
// 验收判据：
//   - failedChainRuns 只认可解析的 issue 锚（involved#<n> / 纯数字 fanout 尾段）；
//     截断乱码尾段（06-18）与整仓父波无锚失败 run 走 orphanFailedRuns 独立上报；
//   - 失败链 briefing 行带 involved/dedup 原文锚（judge 能对上号）；
//   - runJudge 落库前闸：items[].key ∉ 批内 issue 键集 → 判决不可解析，不落库不扇出。
package approvaldiff

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// Test219FailedChainRejectsGarbledAnchor 乱码 fanout 尾段与无锚失败 run 不得进 issue 面。
func Test219FailedChainRejectsGarbledAnchor(t *testing.T) {
	runs := &stubRuns40{runs: []workflow.RunRecord{
		// run 793 形状：无 involved 锚，dedup 尾段是日期/截断词形（06-18）而非 issue 号。
		{Run: 793, Status: "failed", DedupKey: "fanout:792:06-18",
			History: []workflow.HistoryRow{{On: workflow.EdgeInnerTimeout}}},
		// 终止/重派截断：involved 只有整仓，无 #<n>。
		{Run: 794, Status: "failed", Involved: "Repository/global/core_system_workservice",
			History: []workflow.HistoryRow{{On: workflow.EdgeServiceTimeout}}},
		// 合法 involved 锚：仍应归 #219。
		{Run: 795, Status: "failed", Involved: "Repository/global/core_system_workservice#219",
			History: []workflow.HistoryRow{{On: workflow.EdgeInnerTimeout}}},
	}}
	failed := failedChainRuns(runs)
	if _, has := failed["06-18"]; has {
		t.Fatalf("乱码 fanout 尾段不得冒充 issue 键: %+v", failed)
	}
	if len(failed) != 1 || len(failed["219"]) != 1 {
		t.Fatalf("只有 involved#219 可解析锚应进失败面: %+v", failed)
	}
	if line := failed["219"][0]; !strings.Contains(line, "run795") ||
		!strings.Contains(line, "involved=Repository/global/core_system_workservice#219") {
		t.Fatalf("失败链行应带 involved 原文锚（judge 能对上号）: %q", line)
	}
	orphans := orphanFailedRuns(runs)
	if len(orphans) != 2 {
		t.Fatalf("无锚失败 run 应独立上报 2 条，得 %d: %+v", len(orphans), orphans)
	}
	joined := strings.Join(orphans, "\n")
	if !strings.Contains(joined, "run793") || !strings.Contains(joined, "run794") {
		t.Fatalf("孤儿失败上报缺 run 锚: %+v", orphans)
	}
	// 处理状态面：批内 #219 只能由合法锚标 failed-chain，孤儿不得把批内 issue 带偏。
	r := &Runner{Runs: runs}
	st := r.handlingStatuses(context.Background(), workflow.RunRecord{Run: 800,
		Involved: "Repository/global/core_system_workservice"}, []string{"211", "219"})
	if st["211"].FailedChain || st["211"].Status != "open" {
		t.Fatalf("孤儿失败 run 不得误标批内 #211 failed-chain: %+v", st["211"])
	}
	if !st["219"].FailedChain || st["219"].Status != "failed-chain" {
		t.Fatalf("#219 合法失败锚应标 failed-chain: %+v", st["219"])
	}
}

// Test219ValidatePlanKeys 批内键集闸：越界 key（06-18 / 非批内 issue 号）机械拒绝。
func Test219ValidatePlanKeys(t *testing.T) {
	batch := []string{"211", "219"}
	if err := validatePlanKeys([]planItem{{Key: "219"}, {Key: "211"}}, batch); err != nil {
		t.Fatalf("批内 key 应通过: %v", err)
	}
	for _, bad := range []string{"06-18", "18", "06", ""} {
		err := validatePlanKeys([]planItem{{Key: "219"}, {Key: bad}}, batch)
		if err == nil {
			t.Fatalf("越界 key %q 应被拒绝", bad)
		}
		if !strings.Contains(err.Error(), "不在批内") {
			t.Fatalf("拒绝理由应指明批内越界: %v", err)
		}
	}
	if err := validatePlanKeys([]planItem{{Key: "219"}}, nil); err == nil {
		t.Fatal("批键集缺席应 fail-closed 拒绝，不得冒充通过")
	}
}

// Test219RunJudgeRejectsOutOfBatchKeys 端到端：judge 输出 06-18 计划 → 失败收敛，
// WorkflowPlan 不落库（无扇出读源）。
func Test219RunJudgeRejectsOutOfBatchKeys(t *testing.T) {
	repo := newPlanRepoStub()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out, _ := json.Marshal(map[string]any{"choices": []any{
			map[string]any{"message": map[string]string{"content": `{"decision":"worth_fixing","summary":"整批重修","items":[{"key":"06-18","title":"乱码","action":"fix","risk":"low"}]}`}},
		}})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(out)
	}))
	defer srv.Close()
	provider := fmt.Sprintf(`apiVersion: core/v1
kind: Provider
metadata: {name: openai-default, scope: global}
spec:
  config:
    baseUrl: %s
    modelTiers: {low: test-model}
`, srv.URL)
	if _, _, err := repo.Write(context.Background(), &repository.Object{
		Kind: "Provider", Scope: "global", Name: "openai-default", Content: []byte(provider),
	}, "test", "issue219"); err != nil {
		t.Fatalf("Provider 写入失败: %v", err)
	}
	stubGH40(t, `[]`, `[]`) // REST 回评面桩：零外呼
	memo := workflow.NewRunMemo()
	memo.Set(793, "op:issue-list", `[{"key":"211","title":"a"},{"key":"219","title":"b"}]`)
	r := &Runner{
		G:    &Generator{Repo: repo, Timeout: 2 * time.Second, Logf: func(string, ...any) {}},
		Memo: memo,
	}
	_, err := r.runJudge(workflow.RunRecord{Run: 793, Workflow: "gh-issue-trigger",
		Involved: "Repository/global/core_system_workservice"},
		workflow.NodeView{Name: "batch-judge", Op: "judge-issues-batch"})
	if err == nil || !strings.Contains(err.Error(), "判决不可解析") {
		t.Fatalf("越界 key 应失败收敛（判决不可解析），得 err=%v", err)
	}
	if _, gerr := repo.Get(context.Background(), "WorkflowPlan", "global", "plan-run793"); gerr == nil {
		t.Fatal("越界判决不得落库（否则 fanout 会按乱码 key 扇出）")
	}
}
