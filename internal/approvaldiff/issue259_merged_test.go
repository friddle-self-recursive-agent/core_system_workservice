// issue259_merged_test.go —— #259 验收：judge 拣选前自查 origin/main 是否已有锚定该
// issue 的修复提交；命中=直接关闭 issue 且从计划剔除（不建空 worktree 子 run）。
package approvaldiff

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// Test259MainIssueFixCommit fake git 输出：精确 issue 号 + 修复类 subject 才命中。
func Test259MainIssueFixCommit(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "core_system_workservice"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	git := filepath.Join(bin, "git")
	script := "#!/bin/sh\n" +
		"printf 'abc1234\\tfix: TimerTick run 不写 startedAt #259\\n'\n" +
		"printf 'def5678\\tfix: unrelated boundary #2590\\n'\n" +
		"printf 'bad1111\\tmerge branch agent/issue-259\\n'\n" +
		"printf 'bad2222\\tchore: mention #259 without fix prefix\\n'\n"
	if err := os.WriteFile(git, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CORE_DEV_ROOT", root)
	t.Setenv("PATH", bin)

	sha, checked := MainIssueFixCommit(context.Background(), "core_system_workservice", "259")
	if !checked || sha != "abc1234" {
		t.Fatalf("应命中 #259 的 fix 提交 abc1234，得 sha=%q checked=%v", sha, checked)
	}
	// 数字边界：#25 不得命中 #259（桩里只有 #259/#2590）。
	if sha, checked := MainIssueFixCommit(context.Background(), "core_system_workservice", "25"); !checked || sha != "" {
		t.Fatalf("#25 不应命中 #259，得 sha=%q checked=%v", sha, checked)
	}
	// 无本机检出=无法判定（checked=false，不冒充未修）。
	if _, checked := MainIssueFixCommit(context.Background(), "missing_repo", "259"); checked {
		t.Fatal("无本机检出应 checked=false")
	}
}

// Test259MergedIssueClosedAndDeferred 已合入 issue：状态 merged、主动关闭、judge fix 被
// 机械收敛后从计划剔除（不建子 run）。
func Test259MergedIssueClosedAndDeferred(t *testing.T) {
	var closed []string
	r := &Runner{
		Runs: &stubRuns40{},
		IssueMergedLookup: func(_ context.Context, repo, key string) (string, bool) {
			if repo != "core_system_workservice" {
				t.Fatalf("仓库词形应为仓名，得 %q", repo)
			}
			if key == "259" {
				return "abc1234", true
			}
			return "", true
		},
		IssueClose: func(_ context.Context, repo, key string) error {
			closed = append(closed, repo+"#"+key)
			return nil
		},
	}
	st := r.handlingStatuses(context.Background(),
		workflow.RunRecord{Run: 1, Involved: "Repository/global/core_system_workservice#259"}, []string{"259", "260"})
	if !st["259"].Merged || st["259"].MergedCommit != "abc1234" || !st["259"].Handled || st["259"].Status != "merged" {
		t.Fatalf("#259 应判 merged/handled，得 %+v", st["259"])
	}
	if !st["259"].MergedClosed || len(closed) != 1 || closed[0] != "core_system_workservice#259" {
		t.Fatalf("已合入 issue 应主动关闭一次，closed=%v state=%+v", closed, st["259"])
	}
	if st["259"].suggest() != "defer" {
		t.Fatalf("merged 项默认动作应为 defer，得 %q", st["259"].suggest())
	}
	if st["260"].Merged || st["260"].Status != "open" {
		t.Fatalf("#260 未命中应保持 open，得 %+v", st["260"])
	}
	// 防越轨闸：judge 判 fix 且无 re-fix 词形 → defer。
	items := []planItem{{Key: "259", Action: "fix", Reason: "看起来值得修"}, {Key: "260", Action: "fix", Reason: "新缺口"}}
	if n := guardHandledFixes(items, st); n != 1 || items[0].Action != "defer" {
		t.Fatalf("merged 项应被收敛为 defer: n=%d items=%+v", n, items)
	}
	// 计划剔除：merged 项不建子 run；未合入项保留。
	if out, dropped := dropMergedItems(items, st); dropped != 1 || len(out) != 1 || out[0].Key != "260" {
		t.Fatalf("merged 项应从计划剔除，得 dropped=%d out=%+v", dropped, out)
	}
	// 关闭失败=留缺口，不冒充已关闭。
	r2 := &Runner{Runs: &stubRuns40{},
		IssueMergedLookup: func(context.Context, string, string) (string, bool) { return "abc1234", true },
		IssueClose:        func(context.Context, string, string) error { return context.DeadlineExceeded }}
	st2 := r2.handlingStatuses(context.Background(), workflow.RunRecord{Run: 1, Involved: "Repository/global/core_system_workservice#259"}, []string{"259"})
	if st2["259"].MergedClosed {
		t.Fatalf("关闭失败不应标记 MergedClosed: %+v", st2["259"])
	}
	if st2["259"].Status != "merged" {
		t.Fatalf("关闭失败仍应按 merged 防重，得 %+v", st2["259"])
	}
}

// Test259MergedBriefingAnnotated 状态清单明示「已合入 → 直接关闭，不建子 run」。
func Test259MergedBriefingAnnotated(t *testing.T) {
	batch := []byte(`[{"key":"259","title":"a"},{"key":"260","title":"b"}]`)
	states := map[string]*issueHandlingState{
		"259": {Key: "259", Merged: true, MergedCommit: "abc1234", MergedClosed: true, Handled: true, Status: "merged"},
		"260": {Key: "260", Status: "open"},
	}
	out := string(annotateIssueBatch(batch, states))
	if !strings.Contains(out, "已合入") || !strings.Contains(out, "不建子 run") || !strings.Contains(out, "abc1234") {
		t.Fatalf("merged 状态应明示不建子 run:\n%s", out)
	}
	if strings.Contains(out, "#260") {
		t.Fatalf("open 项不进状态清单:\n%s", out)
	}
}
