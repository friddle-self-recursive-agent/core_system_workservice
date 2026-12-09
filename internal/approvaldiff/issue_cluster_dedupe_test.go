// issue_cluster_dedupe_test.go —— 簇员重复词形回归（2026-12-09 产线 run 30928 实证）：
// batch-judge 12 张批判决输出 items[5].cluster=[444,442,441,440…] 而 444/442/441/440
// 又各自作为独立 items 出现在 items[6..9]——此前 validatePlanKeys 整计划拒绝（判决
// 不可解析，计划不落库不扇出）→ 批次全堵。
//
// 验收判据：
//   - cluster 成员同时作为独立 items 出现 → 自动去重（保留簇头项+cluster 数组，剔除
//     独立重复项，日志注记 [cluster-dedupe]），不整计划拒绝，正常落库扇出；
//   - key 完全不在批内 issue 键集（真越界）仍拒绝；
//   - validatePlanKeys 拒绝后 run 级纠正提示记下，重跑时消费一次即焚。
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

// TestClusterDedupeOverlap 独立项 key 已在 cluster 数组 → 剔除独立项（去重不拒绝）；
// 真越界 key（不在批内键集）不在此剔除，交 validatePlanKeys 拒绝。
func TestClusterDedupeOverlap(t *testing.T) {
	logs := []string{}
	logf := func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }
	batch := []string{"439", "440", "441", "442", "443", "444", "445"}
	items := []planItem{
		{Key: "445", Action: "defer"},
		// 簇头项：cluster=[444,442,441,440,443]（含簇头 443）
		{Key: "443", Action: "fix", Cluster: []planMember{
			{Key: "444"}, {Key: "442"}, {Key: "441"}, {Key: "440"}, {Key: "443"},
		}},
		// 簇员又作为独立项出现（产线实证词形）——应被剔除
		{Key: "444", Action: "fix"},
		{Key: "442", Action: "fix"},
		{Key: "441", Action: "fix"},
		{Key: "440", Action: "fix"},
	}
	out := dedupeClusterOverlap(items, batch, logf)
	if len(out) != 2 {
		t.Fatalf("应剔 4 个独立重复项得 2 项，得 %d 项: %+v", len(out), out)
	}
	if out[1].Key != "443" || len(out[1].Cluster) != 5 {
		t.Fatalf("簇头项+cluster 数组应完整保留: %+v", out[1])
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "[cluster-dedupe]") {
		t.Fatalf("应留 [cluster-dedupe] 日志注记: %v", logs)
	}
	if !strings.Contains(logs[0], "444") || !strings.Contains(logs[0], "440") {
		t.Fatalf("注记应列明剔除的簇员键: %v", logs[0])
	}
	// 去重后过闸
	if err := validatePlanKeys(out, batch); err != nil {
		t.Fatalf("去重后应过 validatePlanKeys: %v", err)
	}
	// 真越界：独立项 key 不在批内键集——不剔除，交闸拒绝
	out2 := dedupeClusterOverlap([]planItem{
		{Key: "443", Action: "fix", Cluster: []planMember{{Key: "444"}}},
		{Key: "06-18", Action: "fix"},
	}, batch, logf)
	if len(out2) != 2 {
		t.Fatalf("真越界 key 不得被 dedupe 吞掉（交闸拒绝），得 %d 项", len(out2))
	}
	if err := validatePlanKeys(out2, batch); err == nil {
		t.Fatal("真越界 key 仍应被 validatePlanKeys 拒绝")
	}
}

// TestClusterDedupeRunJudgeFallsThrough 端到端：judge 输出簇员重复词形 → 去重后计划
// 正常落库（plan-run<N> 存在），不再「判决不可解析」堵批。
func TestClusterDedupeRunJudgeFallsThrough(t *testing.T) {
	repo := newPlanRepoStub()
	plan := `{"decision":"worth_fixing","summary":"簇员重复词形","items":[
		{"key":"443","title":"簇头","action":"fix","risk":"low","cluster":["444","442","441","440","443"]},
		{"key":"444","title":"d","action":"fix","risk":"low"},
		{"key":"442","title":"c","action":"fix","risk":"low"},
		{"key":"441","title":"b","action":"fix","risk":"low"},
		{"key":"440","title":"a","action":"fix","risk":"low"},
		{"key":"445","title":"e","action":"defer","risk":"low","reason":"不做"}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out, _ := json.Marshal(map[string]any{"choices": []any{
			map[string]any{"message": map[string]string{"content": plan}},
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
	}, "test", "cluster-dedupe"); err != nil {
		t.Fatalf("Provider 写入失败: %v", err)
	}
	stubGH40(t, `[]`, `[]`)
	memo := workflow.NewRunMemo()
	memo.Set(30928, "op:issue-list", `[{"key":"439","title":"t"},{"key":"440","title":"t"},{"key":"441","title":"t"},{"key":"442","title":"t"},{"key":"443","title":"t"},{"key":"444","title":"t"},{"key":"445","title":"t"}]`)
	r := &Runner{
		G:    &Generator{Repo: repo, Timeout: 2 * time.Second, Logf: func(string, ...any) {}},
		Memo: memo,
	}
	decision, err := r.runJudge(workflow.RunRecord{Run: 30928, Workflow: "gh-issue-trigger",
		Involved: "Repository/global/core_system_workservice"},
		workflow.NodeView{Name: "batch-judge", Op: "judge-issues-batch"})
	if err != nil {
		t.Fatalf("簇员重复词形应去重后放行，得 err=%v", err)
	}
	if decision != "worth_fixing" {
		t.Fatalf("decision=worth_fixing，得 %q", decision)
	}
	if _, gerr := repo.Get(context.Background(), "WorkflowPlan", "global", "plan-run30928"); gerr != nil {
		t.Fatalf("去重后计划应正常落库: %v", gerr)
	}
}

// TestJudgeRetryHintOnReject 拒绝重试纠正提示：validatePlanKeys 拒绝后记 run 级提示，
// popJudgeRetryHint 消费一次即焚；提示词形含「cluster 成员不得同时作为独立 items 出现」。
func TestJudgeRetryHintOnReject(t *testing.T) {
	r := &Runner{}
	if hint := r.popJudgeRetryHint(30928); hint != "" {
		t.Fatalf("未拒绝过的 run 不得有提示，得 %q", hint)
	}
	r.setJudgeRetryHint(30928)
	hint := r.popJudgeRetryHint(30928)
	if hint == "" || !strings.Contains(hint, "cluster 成员不得同时作为独立 items 出现") {
		t.Fatalf("纠正提示应明示 cluster 词形约束: %q", hint)
	}
	if again := r.popJudgeRetryHint(30928); again != "" {
		t.Fatalf("提示应一次即焚，得 %q", again)
	}
}
