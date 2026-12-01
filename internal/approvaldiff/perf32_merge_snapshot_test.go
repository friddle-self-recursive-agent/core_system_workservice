// perf32_merge_snapshot_test.go —— issue #32：N 项计划下 merge-results 只读 join 快照，
// 零 Runs.State() 现查；快照内容进汇总输入；快照缺席诚实降级旧现查路径（零翻转）。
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

// countingRunReader 子 run 读面计数 stub：State() 记调用次数；快照可切换命中/缺席。
type countingRunReader struct {
	stateCalls int
	snap       workflow.ChildOutcomeSnapshot
	hasSnap    bool
	legacy     workflow.RunState
}

func (s *countingRunReader) State() workflow.RunState {
	s.stateCalls++
	return s.legacy
}

func (s *countingRunReader) JoinSnapshotOf(int64) (workflow.ChildOutcomeSnapshot, bool) {
	return s.snap, s.hasSnap
}

// perf32MergeEnv 建 N 项计划实体 + 抓 prompt 的 LLM 网关 + Runner（注入计数 stub）。
func perf32MergeEnv(t *testing.T, n int, reader ChildRunReader) (*Runner, *planRepoStub, *string) {
	t.Helper()
	var captured string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Messages) >= 2 {
			captured = req.Messages[1].Content
		}
		out, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{
			"content": `{"decision":"release","summary":"N 项子链全部收敛"}`,
		}}}})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(out)
	}))
	t.Cleanup(srv.Close)
	repo := newPlanRepoStub()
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
	}, "test", "perf32"); err != nil {
		t.Fatal(err)
	}
	items := make([]planItem, 0, n)
	for i := 0; i < n; i++ {
		items = append(items, planItem{Key: fmt.Sprint(i + 1), Action: "fix"})
	}
	plan := planDoc(workflow.RunRecord{Run: 77, Workflow: "gh-issue-trigger"}, workflow.NodeView{Name: "batch-judge"},
		"worth_fixing", "大批计划", items)
	if _, _, err := repo.Write(context.Background(), &repository.Object{
		Kind: "WorkflowPlan", Scope: "global", Name: "plan-run77", Content: []byte(plan),
	}, "test", "perf32"); err != nil {
		t.Fatal(err)
	}
	memo := workflow.NewRunMemo()
	r := &Runner{
		G:    &Generator{Repo: repo, Timeout: 2 * time.Second, Logf: func(string, ...any) {}},
		Memo: memo, Runs: reader,
	}
	return r, repo, &captured
}

func perf32Snapshot(n int) workflow.ChildOutcomeSnapshot {
	snap := workflow.ChildOutcomeSnapshot{ParentRun: 77, Children: make([]workflow.ChildOutcome, 0, n)}
	for i := 0; i < n; i++ {
		snap.Children = append(snap.Children, workflow.ChildOutcome{
			Run: int64(i + 2), ItemKey: fmt.Sprint(i + 1), Status: workflow.SubRunConverged,
			Phase: "Reporting", Involved: fmt.Sprintf("Repository/global/issue#%d", i+1),
			Decision: map[bool]string{true: "defer", false: "fix"}[i%2 == 0],
			Summary:  fmt.Sprintf("perf32 子链 %d 摘要", i+1),
		})
	}
	return snap
}

// TestPerf32MergeZeroStateQuery N=13 计划下 join 快照命中：merge 不调用 Runs.State()，
// 汇总输入含全部子项结构化终态，汇总稿落库且 decision 还原正确。
func TestPerf32MergeZeroStateQuery(t *testing.T) {
	const n = 13
	stub := &countingRunReader{snap: perf32Snapshot(n), hasSnap: true}
	r, repo, captured := perf32MergeEnv(t, n, stub)
	decision, err := r.runMerge(workflow.RunRecord{Run: 77, Workflow: "gh-issue-trigger",
		Involved: "Repository/global/core_system_workservice"}, workflow.NodeView{Name: "merge-results", Op: "merge-results"})
	if err != nil || decision != "release" {
		t.Fatalf("merge 应产出 release，得 %q err=%v", decision, err)
	}
	if stub.stateCalls != 0 {
		t.Fatalf("join 快照命中时 merge 不应现查 Runs.State()，实测调用 %d 次", stub.stateCalls)
	}
	for i := 0; i < n; i++ {
		want := fmt.Sprintf("run%d status=converged phase=Reporting", i+2)
		if !strings.Contains(*captured, want) {
			t.Fatalf("汇总输入缺子项 %d（%q）:\n%s", i+2, want, *captured)
		}
		if !strings.Contains(*captured, fmt.Sprintf("decision:%s", map[bool]string{true: "defer", false: "fix"}[i%2 == 0])) {
			t.Fatalf("汇总输入缺子项 %d 的 decision:\n%s", i+2, *captured)
		}
	}
	sum, err := repo.Get(context.Background(), "DocumentDiff", "global", "inneragent-merge-results-run77")
	if err != nil || docDecision(string(sum.Content)) != "release" {
		t.Fatalf("汇总稿 decision 回读失败: err=%v\n%s", err, func() string {
			if sum == nil {
				return ""
			}
			return string(sum.Content)
		}())
	}
	for i := 0; i < n; i++ {
		if !strings.Contains(string(sum.Content), fmt.Sprintf("run%d ", i+2)) {
			t.Fatalf("汇总稿未汇聚子项 %d:\n%s", i+2, sum.Content)
		}
	}
	// #226 验收④：汇总稿必须带确定性关闭账（fix=close / defer 留 open 有因）。
	if !strings.Contains(string(sum.Content), "关闭账：close 6 条") ||
		!strings.Contains(string(sum.Content), "留 open 7 条") {
		t.Fatalf("汇总稿缺关闭账（#226）:\n%s", sum.Content)
	}
}

// TestPerf32MergeFallsBackWithoutSnapshot 快照缺席时诚实降级旧 Runs.State() 现查：
// 子链仍完整汇聚，零翻转（既有 merge 行为面不变）。
func TestPerf32MergeFallsBackWithoutSnapshot(t *testing.T) {
	legacy := workflow.RunState{Runs: []workflow.RunRecord{
		{Run: 1, ParentRun: 77, Status: workflow.RunConverged, Phase: "Reporting", Involved: "Repository/global/x",
			History: []workflow.HistoryRow{{Note: "decision:defer"}}},
		{Run: 2, ParentRun: 77, Status: workflow.RunFailed, Phase: "Drafting", Involved: "Repository/global/y",
			History: []workflow.HistoryRow{{Note: "子链失败"}}},
		{Run: 3, ParentRun: 99, Status: workflow.RunConverged, Phase: "Reporting"}, // 非本父 run，须过滤
	}}
	stub := &countingRunReader{legacy: legacy}
	r, repo, captured := perf32MergeEnv(t, 2, stub)
	decision, err := r.runMerge(workflow.RunRecord{Run: 77, Workflow: "gh-issue-trigger"},
		workflow.NodeView{Name: "merge-results", Op: "merge-results"})
	if err != nil || decision != "release" {
		t.Fatalf("降级路径 merge 应仍产出 release，得 %q err=%v", decision, err)
	}
	if stub.stateCalls == 0 {
		t.Fatal("快照缺席时应降级现查 Runs.State()（零翻转）")
	}
	if !strings.Contains(*captured, "run1 status=converged") || !strings.Contains(*captured, "run2 status=failed") {
		t.Fatalf("降级路径应汇聚本父 run 全部子项:\n%s", *captured)
	}
	if strings.Contains(*captured, "run3 ") {
		t.Fatalf("降级路径不应混入其它父 run 的子项:\n%s", *captured)
	}
	sum, err := repo.Get(context.Background(), "DocumentDiff", "global", "inneragent-merge-results-run77")
	if err != nil || !strings.Contains(string(sum.Content), "run1 ") {
		t.Fatalf("降级路径汇总稿落库失败: err=%v", err)
	}
}

// recordingInner 仅记录 RunInner 是否被装饰器透传（验 join 注入不吞内层执行）。
type recordingInner struct{ called bool }

func (x *recordingInner) RunInner(workflow.RunRecord, workflow.NodeView) (string, error) {
	x.called = true
	return "", nil
}

// perf32JoinRuns 建一个父 run + n 个终态子项投影（不挂 Store——纯内存 join 面）。
func perf32JoinRuns(t *testing.T, n int) *workflow.RunLog {
	t.Helper()
	runs := workflow.NewRunLog(nil)
	runs.StartRun(workflow.TriggerRecord{Seq: 1, Type: "manual", Route: "workflows/perf32-parent", ReceivedAt: time.Now()},
		workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "perf32-parent"})
	refs := make([]workflow.SubRunRef, 0, n)
	for i := 0; i < n; i++ {
		runs.StartRun(workflow.TriggerRecord{Seq: int64(i + 2), Type: "sub:plan-item", Route: "workflows/perf32-parent",
			DedupKey: fmt.Sprintf("fanout:1:k%d", i+1), ReceivedAt: time.Now(), ParentRun: 1},
			workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "perf32-parent"})
		refs = append(refs, workflow.SubRunRef{Run: int64(i + 2), ItemKey: fmt.Sprintf("k%d", i+1), Status: workflow.SubRunConverged})
	}
	runs.AttachSubRuns(1, refs)
	return runs
}

// TestPerf32JoinAgentMaterializesBeforeMerge 装饰器在 merge-results 派发前落定快照并
// 透传内层执行；非 merge 节点零动作（不冒充 join 产物）。
func TestPerf32JoinAgentMaterializesBeforeMerge(t *testing.T) {
	runs := perf32JoinRuns(t, 3)
	inner := &recordingInner{}
	agent := &JoinSnapshotAgent{Inner: inner, Runs: runs}
	if _, err := agent.RunInner(workflow.RunRecord{Run: 1}, workflow.NodeView{Op: MergeOp}); err != nil {
		t.Fatal(err)
	}
	if !inner.called {
		t.Fatal("装饰器应透传内层 RunInner（不吞 merge 执行）")
	}
	snap, ok := runs.JoinSnapshotOf(1)
	if !ok || len(snap.Children) != 3 {
		t.Fatalf("merge 派发前应落定 join 快照: ok=%v snap=%+v", ok, snap)
	}
	other := perf32JoinRuns(t, 2)
	if _, err := (&JoinSnapshotAgent{Inner: &recordingInner{}, Runs: other}).RunInner(
		workflow.RunRecord{Run: 1}, workflow.NodeView{Op: "generic"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := other.JoinSnapshotOf(1); ok {
		t.Fatal("非 merge-results 节点不应落 join 快照（零动作）")
	}
}

// TestPerf32SnapshotReadProjection 快照消费投影词面直验（status/phase/decision/summary 一行一项）。
func TestPerf32SnapshotReadProjection(t *testing.T) {
	r := &Runner{Runs: &countingRunReader{snap: perf32Snapshot(2), hasSnap: true}}
	got, ok := r.childOutcomesFromSnapshot(77)
	if !ok {
		t.Fatal("快照应命中")
	}
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) != 2 {
		t.Fatalf("应一行一项，得 %d 行: %q", len(lines), got)
	}
	if !strings.Contains(lines[0], "run2 status=converged phase=Reporting involved=Repository/global/issue#1 note=decision:defer perf32 子链 1 摘要") {
		t.Fatalf("快照投影词面错误: %q", lines[0])
	}
}
