// runner_plan_test.go —— #6 batch-judge 计划落库 → fanout 读源 → join 后 merge 汇聚的真数据面验收。
// 用 httptest 冒充 OpenAI 兼容网关，验证 Runner 产出的 WorkflowPlan 实体词形与
// fanout launcher 的 items 行解析契约一致，且 merge 节点读回子 run 终态并落汇总稿。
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

type planRepoStub struct{ objs map[string]*repository.Object }

func newPlanRepoStub() *planRepoStub { return &planRepoStub{objs: map[string]*repository.Object{}} }

func planKey(kind, scope, name string) string { return kind + "/" + scope + "/" + name }

func (s *planRepoStub) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	o, ok := s.objs[planKey(kind, scope, name)]
	if !ok {
		return nil, fmt.Errorf("not found: %s", planKey(kind, scope, name))
	}
	cp := *o
	return &cp, nil
}

func (s *planRepoStub) List(_ context.Context, kind, scope string) ([]*repository.Object, error) {
	out := []*repository.Object{}
	for _, o := range s.objs {
		if o.Kind == kind && (scope == "" || o.Scope == scope) {
			out = append(out, o)
		}
	}
	return out, nil
}

func (s *planRepoStub) Write(_ context.Context, o *repository.Object, _, _ string) (int64, string, error) {
	s.objs[planKey(o.Kind, o.Scope, o.Name)] = o
	return 1, "create", nil
}

func (s *planRepoStub) Watch(context.Context) (<-chan string, error) { return make(chan string), nil }
func (s *planRepoStub) Close() error                                 { return nil }

// fakeLLM 按 system 提示词分派 judge / merge 两段词形（OpenAI 兼容 chat 响应）。
func fakeLLM(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) < 2 {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		sys := req.Messages[0].Content
		content := `{"decision":"worth_fixing","summary":"两条同根因","items":[` +
			`{"key":"5","title":"执行面空转","action":"fix","risk":"low"},` +
			`{"key":"6","title":"零回评","action":"defer","reason":"与5同根因合并","risk":"low"}]}`
		if strings.Contains(sys, "交叉汇总 agent") {
			content = `{"decision":"release","summary":"两条子链均完成"}`
		}
		out, _ := json.Marshal(map[string]any{"choices": []any{
			map[string]any{"message": map[string]string{"content": content}},
		}})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(out)
	}))
}

func judgeTestRunner(t *testing.T, repo *planRepoStub, runs *workflow.RunLog) *Runner {
	t.Helper()
	srv := fakeLLM(t)
	t.Cleanup(srv.Close)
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
	}, "test", "judge-plan"); err != nil {
		t.Fatalf("Provider 写入失败: %v", err)
	}
	memo := workflow.NewRunMemo()
	memo.Set(77, "op:issue-list", `[{"key":"5","title":"执行面空转"},{"key":"6","title":"零回评"}]`)
	return &Runner{
		G:    &Generator{Repo: repo, Timeout: 2 * time.Second, Logf: func(string, ...any) {}},
		Memo: memo, Runs: runs,
	}
}

// TestJudgePlanPersistedAndFanoutReadable 批量合判产物落库（WorkflowPlan）+ 行词形与
// fanout launcher 的 items 解析契约一致（"- {json}" 行）+ defers 理由入账（回评内容源）。
func TestJudgePlanPersistedAndFanoutReadable(t *testing.T) {
	repo := newPlanRepoStub()
	r := judgeTestRunner(t, repo, nil)
	decision, err := r.runJudge(workflow.RunRecord{Run: 77, Workflow: "gh-issue-trigger",
		Involved: "Repository/global/core_system_workservice"}, workflow.NodeView{Name: "batch-judge", Op: "judge-issues-batch"})
	if err != nil || decision != "worth_fixing" {
		t.Fatalf("judge 应产出 worth_fixing，得 %q err=%v", decision, err)
	}
	o, err := repo.Get(context.Background(), "WorkflowPlan", "global", "plan-run77")
	if err != nil {
		t.Fatalf("WorkflowPlan 实体未落库（fanout 读源缺口）: %v", err)
	}
	gotDecision, _, items, ok := parsePlanDoc(string(o.Content))
	if !ok || gotDecision != "worth_fixing" || len(items) != 2 {
		t.Fatalf("计划实体回读失败: ok=%v decision=%q items=%+v", ok, gotDecision, items)
	}
	if items[0].Action != "fix" || items[1].Action != "defer" || !strings.Contains(items[1].Reason, "同根因") {
		t.Fatalf("fix/defer 与不做理由应如实落计划: %+v", items)
	}
	// fanout_bridge.parsePlanItems 消费的行形态：TrimSpace 后 "- {json}" 且键非空。
	fanoutRows := 0
	for _, line := range strings.Split(string(o.Content), "\n") {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "- {") && strings.HasSuffix(s, "}") {
			var row struct {
				Key    string `json:"key"`
				Action string `json:"action"`
			}
			if json.Unmarshal([]byte(s[2:]), &row) == nil && row.Key != "" {
				fanoutRows++
			}
		}
	}
	if fanoutRows != 2 {
		t.Fatalf("计划实体应有 2 行可被 fanout launcher 解析，得 %d", fanoutRows)
	}
}

// TestMergeResultsAggregatesChildren join 后汇聚节点读子 run 终态、对照计划落汇总稿，
// 并产出 release 判断词驱动发版判断边（默认空词=跳过发版）。
func TestMergeResultsAggregatesChildren(t *testing.T) {
	repo := newPlanRepoStub()
	// 计划实体预置（judge 产物——runJudge 已单独验收，此处只验 merge 读面）。
	plan := planDoc(workflow.RunRecord{Run: 77, Workflow: "gh-issue-trigger"}, workflow.NodeView{Name: "batch-judge"},
		"worth_fixing", "两条同根因", []planItem{
			{Key: "5", Action: "fix"}, {Key: "6", Action: "defer", Reason: "与5同根因合并"},
		})
	if _, _, err := repo.Write(context.Background(), &repository.Object{
		Kind: "WorkflowPlan", Scope: "global", Name: "plan-run77", Content: []byte(plan),
	}, "test", "merge"); err != nil {
		t.Fatal(err)
	}
	childSpec := workflow.SpecFunc(func(string) workflow.SpecView {
		return workflow.SpecView{Phases: []string{"Idle", "Planning"}}
	})
	runs := workflow.NewRunLog(&workflow.RunOptions{Specs: childSpec})
	for _, key := range []string{"5", "6"} {
		runs.StartRun(workflow.TriggerRecord{Seq: 1, Type: "sub:plan-item", DedupKey: "fanout:77:" + key,
			ReceivedAt: time.Now(), Route: "workflows/gh-issue-trigger", ParentRun: 77},
			workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "gh-issue-trigger"})
	}
	// issue #281 发版判据收紧：fix 子链必须已登记真实 commit 才构成 release 证据。
	runs.RecordCommits(1, []workflow.RunCommitRef{{SHA: "a1b2c3dfix1", Message: "fix #5"}})
	r := judgeTestRunner(t, repo, runs)
	// issue #281 语义：release 判据=commit 支撑的 converged 修复链；本 fixture 子链
	// 未推进到 converged 终态（聚合测试只验读面），LLM 单方 release 被判据收口为空词。
	decision, err := r.runMerge(workflow.RunRecord{Run: 77, Workflow: "gh-issue-trigger",
		Involved: "Repository/global/core_system_workservice"}, workflow.NodeView{Name: "merge-results", Op: "merge-results"})
	if err != nil {
		t.Fatalf("merge 执行失败: %v", err)
	}
	sum, err := repo.Get(context.Background(), "DocumentDiff", "global", "inneragent-merge-results-run77")
	if err != nil {
		t.Fatalf("汇总稿未落库: %v", err)
	}
	if docDecision(string(sum.Content)) != decision {
		t.Fatalf("汇总稿 decision 回读不一致: 稿=%q 返回=%q", docDecision(string(sum.Content)), decision)
	}
	if !strings.Contains(string(sum.Content), "run1") || !strings.Contains(string(sum.Content), "run2") {
		t.Fatalf("汇总稿应汇聚全部子 run 终态:\n%s", sum.Content)
	}
	if strings.Contains(string(sum.Content), "run0") {
		t.Fatalf("汇总稿不应混入父 run 自身:\n%s", sum.Content)
	}
}
