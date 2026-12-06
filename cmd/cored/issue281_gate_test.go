// issue281_gate_test.go —— issue #281 根因①回归：issue 词形 involved 原文三路全空时，
// developer 会话不再派发（占位稿不再冒充修复完成）——拉起投影显式 failed、run 保持挂起。
package main

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// TestIssueWordUnreadableHitAndMiss 判别函数词形门：issue 键在场=可读；issue 缺席且
// involved（run 或 planItem）可解析 `<repo>#<n>`=命中；非 issue 词形=不命中。
func TestIssueWordUnreadableHitAndMiss(t *testing.T) {
	memo := workflow.NewRunMemo()
	memo.Set(31, "planItem", map[string]any{"involved": "Repository/global/core_system_workservice#281"})

	// briefing.issue 在场=可读，不命中。
	if _, _, hit := issueWordUnreadable(workflow.RunRecord{Run: 31, Involved: "Repository/global/x#1"}, map[string]any{"issue": "#1 t"}, memo); hit {
		t.Fatal("issue 原文在场不应判不可读")
	}
	// run.Involved 直解命中。
	repo, num, hit := issueWordUnreadable(workflow.RunRecord{Run: 31, Involved: "Repository/global/foo#281"}, map[string]any{}, memo)
	if !hit || repo != "foo" || num != 281 {
		t.Fatalf("run.Involved 词形应命中，got repo=%s num=%d hit=%v", repo, num, hit)
	}
	// planItem.involved 回补命中（嵌套词形 involved）。
	repo, num, hit = issueWordUnreadable(workflow.RunRecord{Run: 31, Involved: "Workflow/global/ref-chain"}, map[string]any{}, memo)
	if !hit || repo != "core_system_workservice" || num != 281 {
		t.Fatalf("planItem.involved 回补应命中，got repo=%s num=%d hit=%v", repo, num, hit)
	}
	// 两路都非 issue 词形=不命中（照常派发零翻转；用无 planItem 锚的 run）。
	if _, _, hit := issueWordUnreadable(workflow.RunRecord{Run: 32, Involved: "Repository/global/foo"}, map[string]any{}, memo); hit {
		t.Fatal("非 issue 词形不应命中")
	}
}

// TestSpawnGateIssueUnreadable281 developer 会话 + issue 词形 + briefing.issue 缺席
// → 不派发占位稿会话：拉起投影终态 failed（缺口可见），不出站空转。
func TestSpawnGateIssueUnreadable281(t *testing.T) {
	memo := workflow.NewRunMemo()
	memo.Set(41, "planItem", map[string]any{
		"involved": "Repository/global/no-such-repo-xyz-281#999999", // 不可达仓号=三路全空
		"key":      "k281",
	})
	spawns := workflow.NewServiceSpawnLog(nil)
	b := newServiceSpawnBridge(spawns, "127.0.0.1:1", nil, &fakeSpec291Repo{objs: map[string]*repository.Object{}}, memo, func(string, ...any) {})

	run := workflow.RunRecord{Run: 41, Workflow: "gh-issue-trigger", Phase: "Executing", Involved: "Repository/global/no-such-repo-xyz-281#999999"}
	node := workflow.NodeView{Name: "developer-system", Phase: "Executing", Service: "developer-system", Op: "develop"}
	b.SpawnFromRun(run, node)

	st := waitSpawnStatus(t, spawns, workflow.SpawnFailed, 1)
	rec := st.Records[0]
	if rec.Status != workflow.SpawnFailed {
		t.Fatalf("#281 占位稿闸应落 failed，got=%q", rec.Status)
	}
}
