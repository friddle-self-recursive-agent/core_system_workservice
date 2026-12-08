package main

import (
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// TestBriefingBudgetCheckpoint363 #363 重派会话 briefing 必带预算档与 checkpoint 上下文：
// 首次派发（无草稿）零翻转；收割后才注入续跑稿，会话不再从头重写。
func TestBriefingBudgetCheckpoint363(t *testing.T) {
	memo := workflow.NewRunMemo()
	plan := map[string]any{"filesTouched": make([]any, 8)}
	memo.Set(42, "planItem", plan)
	memo.Set(42, "serviceCheckpoint", map[string]any{
		"word":      workflow.CheckpointResumeWord,
		"node":      "developer-system",
		"completed": []string{"service-spawn: 起跑", "service-retry: 收割点"},
		"remaining": "剩余=未收口部分，按工作树核对",
	})
	gov := scheme.RunGovernanceDefaults()
	runs := workflow.NewRunLog(&workflow.RunOptions{
		ServiceBudgetOf: func(r workflow.RunRecord) (workflow.ServiceBudget, bool) {
			p := memo.GetMap(r.Run, "planItem")
			if p == nil {
				return workflow.ServiceBudget{}, false
			}
			return workflow.ServiceBudgetFor(p, gov), true
		},
	})
	b := &serviceSpawnBridge{memo: memo, runs: runs}

	brief := b.briefing(workflow.RunRecord{Run: 42, Phase: "Executing"})
	budget, ok := brief["serviceBudget"].(map[string]any)
	if !ok || budget["tier"] != workflow.ServiceBudgetTierLarge || budget["timeout"] != (120*time.Minute).String() {
		t.Fatalf("大件档预算应随 briefing 进会话，得 %+v", brief["serviceBudget"])
	}
	if _, ok := brief["checkpoint"].(map[string]any); !ok {
		t.Fatalf("checkpoint 稿应随重派 briefing 注入，得 %+v", brief)
	}
	note, _ := brief["checkpointNote"].(string)
	if !strings.Contains(note, workflow.CheckpointResumeWord) || !strings.Contains(note, "剩余") {
		t.Fatalf("checkpoint 人话词形缺续跑/剩余: %q", note)
	}

	// 另起 run 无草稿=首次派发零翻转（不编造 checkpoint）。
	first := b.briefing(workflow.RunRecord{Run: 43, Phase: "Executing"})
	if _, ok := first["checkpoint"]; ok {
		t.Fatalf("首次派发不应带 checkpoint，得 %+v", first)
	}
}
