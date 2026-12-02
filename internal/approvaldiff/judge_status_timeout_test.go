package approvaldiff

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// TestJudgeHandlingStatusTimeoutStillReachesChat #231 回归：处理状态查询（逐 issue 回评/
// 重开/commit 落地 git）必须有独立预算；预算到点后保留部分状态继续判，LLM 仍然发车并
// 产出 WorkflowPlan。原先该段无界，git 卡住时 judge 只留 enter/inner-retry，chat 永不开始。
func TestJudgeHandlingStatusTimeoutStillReachesChat(t *testing.T) {
	repo := newPlanRepoStub()
	llm := fakeLLM(t)
	t.Cleanup(llm.Close)
	provider := fmt.Sprintf(`apiVersion: core/v1
kind: Provider
metadata: {name: openai-default, scope: global}
spec:
  config:
    baseUrl: %s
    modelTiers: {low: test-model}
`, llm.URL)
	if _, _, err := repo.Write(context.Background(), &repository.Object{
		Kind: "Provider", Scope: "global", Name: "openai-default", Content: []byte(provider),
	}, "test", "judge-status-timeout"); err != nil {
		t.Fatal(err)
	}

	// 两个 issue，命中带 commit 的修复回评 → 会走 commitLandState；假 git 卡住。
	comments := `[{"body":"gh-issue-trigger 自动修复链已处理该 issue（converged，commit=deadbeef）","created_at":"2026-12-02T00:00:00Z"}]`
	stubGH40(t, comments, `[]`)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "core_system_workservice"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexec /bin/sleep 5\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CORE_DEV_ROOT", root)
	t.Setenv("PATH", bin)

	memo := workflow.NewRunMemo()
	memo.Set(231, "op:issue-list", `[{"key":"5","title":"执行面空转"},{"key":"6","title":"零回评"}]`)
	var logs []string
	g := &Generator{
		Repo: repo, Timeout: 2 * time.Second,
		Logf: func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) },
	}
	r := &Runner{G: g, Memo: memo, HandlingStatusTimeout: 200 * time.Millisecond}

	start := time.Now()
	decision, err := r.runJudge(workflow.RunRecord{Run: 231, Workflow: "gh-issue-trigger",
		Involved: "Repository/global/core_system_workservice"},
		workflow.NodeView{Name: "batch-judge", Op: "judge-issues-batch"})
	if err != nil || decision != "worth_fixing" {
		t.Fatalf("状态查询超时后仍应产出 judgement，得 decision=%q err=%v；logs=\n%s", decision, err, strings.Join(logs, "\n"))
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("judge 被状态查询拖住 %s（应有独立预算）", elapsed)
	}
	joined := strings.Join(logs, "\n")
	for _, want := range []string{
		"judge stage=handling-statuses start",
		"judge stage=handling-statuses done",
		"timeout=true",
		"judge stage=chat start",
		"judge stage=chat done",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("trace 缺 %q；logs=\n%s", want, joined)
		}
	}
}
