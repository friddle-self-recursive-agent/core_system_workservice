// issue117_single_fix_release_test.go —— #117：merge-results 单点修复轻量发版。
// LLM 仍按旧词面判定「不构成大规模功能修复完成→不发版」时，引擎须以 converged
// 修复链为确定性证据强制 release；无 converged 修复链时稿面须给出 commit/push 计划
// 与后续批次锚（不再只写否定结论）。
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

// issue117MergeEnv LLM 固定返回「单点不构成大规模→不发版」的旧判词，验证引擎确定性纠偏。
func issue117MergeEnv(t *testing.T, children []workflow.ChildOutcome) (*Runner, *planRepoStub, *countingRunReader) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		out, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{
			"content": `{"decision":"","summary":"仅1项修复完成，不构成大规模功能修复完成"}`,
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
	}, "test", "issue117"); err != nil {
		t.Fatal(err)
	}
	plan := planDoc(workflow.RunRecord{Run: 77, Workflow: "gh-issue-trigger"},
		workflow.NodeView{Name: "batch-judge"}, "worth_fixing", "在途滤重后仅剩单点",
		[]planItem{{Key: "117", Action: "fix", Title: "merge-results 单点修复不发版"}})
	if _, _, err := repo.Write(context.Background(), &repository.Object{
		Kind: "WorkflowPlan", Scope: "global", Name: "plan-run77", Content: []byte(plan),
	}, "test", "issue117"); err != nil {
		t.Fatal(err)
	}
	reader := &countingRunReader{
		snap:    workflow.ChildOutcomeSnapshot{ParentRun: 77, Children: children},
		hasSnap: true,
	}
	r := &Runner{
		G:    &Generator{Repo: repo, Timeout: 2 * time.Second, Logf: func(string, ...any) {}},
		Memo: workflow.NewRunMemo(), Runs: reader,
	}
	return r, repo, reader
}

// TestIssue117SingleConvergedFixTriggersRelease 单点 converged 修复链即发版（轻量 release），
// 不再因「仅 1 项修复完成/不构成大规模」把已 commit 的修复永久留在 Local 分支。
func TestIssue117SingleConvergedFixTriggersRelease(t *testing.T) {
	r, repo, reader := issue117MergeEnv(t, []workflow.ChildOutcome{{
		Run: 1, ItemKey: "117", Status: workflow.SubRunConverged, Phase: "Reporting",
		Involved: "Repository/global/core_system_workservice#117",
		Decision: "fix", Summary: "commit 77b2750，go test 全绿",
	}})
	decision, err := r.runMerge(workflow.RunRecord{Run: 77, Workflow: "gh-issue-trigger",
		Involved: "Repository/global/core_system_workservice#117"},
		workflow.NodeView{Name: "merge-results", Op: "merge-results"})
	if err != nil || decision != "release" {
		t.Fatalf("单点 converged 修复链应触发 release，得 %q err=%v", decision, err)
	}
	if reader.stateCalls != 0 {
		t.Fatalf("快照命中不应现查 Runs.State()，实测 %d 次", reader.stateCalls)
	}
	obj, err := repo.Get(context.Background(), "DocumentDiff", "global", "inneragent-merge-results-run77")
	if err != nil || obj == nil {
		t.Fatalf("汇总稿未落库: err=%v", err)
	}
	content := string(obj.Content)
	if docDecision(content) != "release" {
		t.Fatalf("汇总稿 decision 应为 release:\n%s", content)
	}
	for _, want := range []string{"发版/推送计划", "run1", "repo-push", "后续批次锚=run77/"} {
		if !strings.Contains(content, want) {
			t.Fatalf("汇总稿缺推送计划要素 %q:\n%s", want, content)
		}
	}
}

// TestIssue117NoConvergedFixReportsPushPlan 无 converged 修复链时不发版，但必须写明
// 无 commit 可推的原因与后续批次锚（缺陷③：不发版只剩否定结论）。
func TestIssue117NoConvergedFixReportsPushPlan(t *testing.T) {
	r, repo, _ := issue117MergeEnv(t, []workflow.ChildOutcome{{
		Run: 1, ItemKey: "117", Status: workflow.SubRunFailed, Phase: "Executing",
		Involved: "Repository/global/core_system_workservice#117", Summary: "构建未通过",
	}})
	decision, err := r.runMerge(workflow.RunRecord{Run: 77, Workflow: "gh-issue-trigger",
		Involved: "Repository/global/core_system_workservice#117"},
		workflow.NodeView{Name: "merge-results", Op: "merge-results"})
	if err != nil || decision != "" {
		t.Fatalf("无 converged 修复链应跳过发版，得 %q err=%v", decision, err)
	}
	obj, err := repo.Get(context.Background(), "DocumentDiff", "global", "inneragent-merge-results-run77")
	if err != nil || obj == nil {
		t.Fatalf("汇总稿未落库: err=%v", err)
	}
	content := string(obj.Content)
	for _, want := range []string{"未发版说明", "无 commit 可推", "后续批次锚=run77/"} {
		if !strings.Contains(content, want) {
			t.Fatalf("汇总稿缺不发版计划要素 %q:\n%s", want, content)
		}
	}
	if strings.Contains(content, "decision: release") {
		t.Fatalf("无 converged 修复链不应发版:\n%s", content)
	}
}

// TestIssue117DeferChildIsNotReleaseEvidence defer 子链不下发、无 commit，即便 converged
// 也不能充作发版证据（避免空转发版）。
func TestIssue117DeferChildIsNotReleaseEvidence(t *testing.T) {
	r, _, _ := issue117MergeEnv(t, []workflow.ChildOutcome{{
		Run: 1, ItemKey: "117", Status: workflow.SubRunConverged, Phase: "Reporting",
		Involved: "Repository/global/core_system_workservice#117", Decision: "defer", Summary: "与已修项同根因",
	}})
	decision, err := r.runMerge(workflow.RunRecord{Run: 77, Workflow: "gh-issue-trigger",
		Involved: "Repository/global/core_system_workservice#117"},
		workflow.NodeView{Name: "merge-results", Op: "merge-results"})
	if err != nil || decision != "" {
		t.Fatalf("仅 defer 子链不应发版，得 %q err=%v", decision, err)
	}
}
