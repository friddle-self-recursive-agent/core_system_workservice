package approvaldiff

import (
	"context"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"strings"
	"testing"
	"time"
)

func TestIssueFixClaim(t *testing.T) {
	for _, s := range []string{"Unresolved execution fault abc123456789", "not fixed in abc123456", "unmerged abc123456", "【外部修复验收未过】已修复 commit=abc123456"} {
		if _, ok := ExternalFixDeclaration(s); ok {
			t.Fatal(s)
		}
	}
	if sha, ok := ExternalFixDeclaration("resolved in abc123456"); !ok || sha != "abc123456" {
		t.Fatal(sha)
	}
}
func TestIssueRulesBypassAgentAndLeavePlan(t *testing.T) {
	repo := newMemPlanRepo()
	r := &Runner{G: &Generator{Repo: repo, Logf: func(string, ...any) {}}, Runs: &stubTraceRuns{}, Memo: workflow.NewRunMemo()}
	run := workflow.RunRecord{Run: 72, Type: "TimerTick", StartedAt: time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC), Involved: "Repository/global/sample", Workflow: "scan"}
	node := workflow.NodeView{Name: "judge", Op: "judge-issues-batch", Params: map[string]any{"issueRules": map[string]any{"title": "check", "body": "no evidence", "reviewedBefore": "2026-01-02T00:00:00Z"}}}
	batch := `[{"key":"1","title":"check","body":"no evidence","updated_at":"2026-01-01T00:00:00Z"}]`
	r.Memo.Set(run.Run, "op:issue-list", batch)
	dec, err := r.runJudge(run, node)
	if err != nil || dec != "defer" {
		t.Fatal(dec, err)
	}
	obj, err := repo.Get(context.Background(), "WorkflowPlan", "global", "plan-run72")
	if err != nil || !strings.Contains(string(obj.Content), "reviewed-template") {
		t.Fatal(obj, err)
	}
	run.Type = "GhIssueEvent"
	raw, summary, err := r.filterScheduledIssues(context.Background(), run, node, []byte(batch))
	if err != nil || string(raw) != batch || summary != "" {
		t.Fatal(err, summary)
	}
	node.Params = map[string]any{"codeSummary": true}
	node.Name = "merge"
	dec, err = r.runMerge(run, node)
	if err != nil || dec != "" {
		t.Fatal(dec, err)
	}
}

func TestStructuredBriefWithoutProvider(t *testing.T) {
	repo := newMemPlanRepo()
	r := &Runner{G: &Generator{Repo: repo, Logf: func(string, ...any) {}}, Memo: workflow.NewRunMemo()}
	run := workflow.RunRecord{Run: 83, Involved: "Repository/global/demo#1"}
	node := workflow.NodeView{Name: "brief", Op: "apply-doc", Params: map[string]any{"structuredBrief": true}}
	r.Memo.Set(run.Run, "planItem", map[string]any{"action": "fix", "key": "1", "title": "timeout", "reason": "retry budget"})
	for i := 0; i < 2; i++ {
		if _, err := r.runApplyDoc(run, node); err != nil {
			t.Fatal(err)
		}
	}
	obj, err := repo.Get(context.Background(), "DocumentDiff", "global", "inneragent-brief-"+anchorSlug(run.Involved, run.Run)+"-1")
	if err != nil || !strings.Contains(string(obj.Content), "retry budget") {
		t.Fatal(obj, err)
	}
}
