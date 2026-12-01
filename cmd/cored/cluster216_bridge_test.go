// cluster216_bridge_test.go —— #216 聚类载荷读侧：fanout 会话数<issue 数、briefing 簇员
// 原文、ops 逐 issue 回评参数与标签。
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestPlanClusterMembersTypeForms(t *testing.T) {
	plan := map[string]any{
		"key": "216", "title": "簇头", "involved": "Repository/global/core_system_workservice#216",
		"cluster": []any{"216", "215"},
	}
	got := planClusterMembers(plan)
	if len(got) != 2 || got[0].Key != "216" || got[1].Key != "215" {
		t.Fatalf("字符串簇员读取失败: %+v", got)
	}
	plan["cluster"] = []fanMember{{Key: "216", Title: "a"}, {Key: "215", Title: "b"}}
	got = planClusterMembers(plan)
	if len(got) != 2 || got[1].Title != "b" {
		t.Fatalf("具体切片簇员读取失败: %+v", got)
	}
	// 只列其余成员：簇头应补齐在首位。
	plan["cluster"] = []any{"215"}
	got = planClusterMembers(plan)
	if len(got) != 2 || got[0].Key != "216" {
		t.Fatalf("簇头缺失应补齐: %+v", got)
	}
	if planClusterTag(plan) != "" {
		t.Fatalf("无标签应为空词")
	}
}

func TestFanLaunchItemsMergesLegacyAndKeepsJudgeClusters(t *testing.T) {
	legacy := []fanItem{
		{Key: "216", Action: "fix", Surface: "engine", Involved: "Repository/global/core_system_workservice#216"},
		{Key: "215", Action: "fix", Surface: "engine", Involved: "Repository/global/core_system_workservice#215"},
		{Key: "214", Action: "fix", Surface: "engine", Involved: "Repository/global/core_system_workservice#214"},
		{Key: "213", Action: "defer", Surface: "engine"},
	}
	got := fanLaunchItems(legacy)
	if len(got) != 2 {
		t.Fatalf("存量 3 fix 应并 1 簇 + defer 1 项，得 %d: %+v", len(got), got)
	}
	if got[0].Key != "216" || len(got[0].Cluster) != 3 || got[0].ClusterTag != "engine" {
		t.Fatalf("兼容并簇不符: %+v", got[0])
	}
	// 新代 judge 已给聚类标签（即使单 issue）——不得再按面二次并簇（同面不同文件域会串）。
	fresh := []fanItem{
		{Key: "216", Action: "fix", Surface: "engine", ClusterTag: "engine", Cluster: []fanMember{{Key: "216"}}},
		{Key: "215", Action: "fix", Surface: "engine", ClusterTag: "engine", Cluster: []fanMember{{Key: "215"}}},
	}
	if got := fanLaunchItems(fresh); len(got) != 2 {
		t.Fatalf("新代 judge 单 issue 项不应二次并簇，得 %d: %+v", len(got), got)
	}
}

func TestFanoutLaunchUsesHeadIssueKeyPerCluster(t *testing.T) {
	memo := workflow.NewRunMemo()
	memo.Set(1, "planItems", []any{
		map[string]any{"key": "216", "title": "a", "action": "fix", "surface": "engine", "involved": "Repository/global/core_system_workservice#216"},
		map[string]any{"key": "215", "title": "b", "action": "fix", "surface": "engine", "involved": "Repository/global/core_system_workservice#215"},
		map[string]any{"key": "214", "title": "c", "action": "defer", "surface": "engine", "involved": "Repository/global/core_system_workservice#214"},
	})
	b := &fanoutBridge{memo: memo}
	specs := b.LaunchChildRuns(workflow.RunRecord{Run: 1}, workflow.NodeView{Name: "fanout-fixes"})
	if len(specs) != 2 {
		t.Fatalf("2 fix 应并 1 簇 + 1 defer，得 %d: %+v", len(specs), specs)
	}
	if specs[0].Key != "216" {
		t.Fatalf("簇子 run 键应为簇头 issue 号（worktrees/issue-216 可落地），得 %q", specs[0].Key)
	}
	if specs[0].Payload["clusterDirective"] == nil {
		t.Fatalf("簇载荷应带逐 issue 独立 commit 指令: %+v", specs[0].Payload)
	}
	if specs[1].Key != "214" {
		t.Fatalf("defer 项应逐 issue 单列: %+v", specs[1])
	}
}

func TestClusterIssueCommentParamsAndBody(t *testing.T) {
	t.Setenv("CORE_DEV_ROOT", t.TempDir()) // 无 worktree=不查/不编造 SHA
	memo := workflow.NewRunMemo()
	memo.Set(9, "planItem", map[string]any{
		"key": "216", "title": "簇头", "action": "fix", "involved": "Repository/global/core_system_workservice#216",
		"cluster": []any{
			map[string]any{"key": "216", "title": "簇头", "involved": "Repository/global/core_system_workservice#216"},
			map[string]any{"key": "215", "title": "簇员", "involved": "Repository/global/core_system_workservice#215"},
		},
	})
	b := &opsRunBridge{memo: memo}
	base := map[string]any{"repo": "core_system_workservice", "number": int64(216), "body": "模板"}
	run := workflow.RunRecord{Run: 9, Involved: "Repository/global/core_system_workservice#216"}
	ps := b.clusterIssueCommentParams(run, base)
	if len(ps) != 2 || ps[0]["number"].(int64) != 216 || ps[1]["number"].(int64) != 215 {
		t.Fatalf("逐 issue 回评参数不符: %+v", ps)
	}
	if ps[1]["repo"] != "core_system_workservice" {
		t.Fatalf("repo 未随簇员定位: %+v", ps[1])
	}
	body := b.enrichFeedbackBodyForIssue(run, ps[1], "模板")
	if !strings.Contains(body, "簇内 issue #215") || !strings.Contains(body, "worktrees/issue-215") {
		t.Fatalf("逐 issue 回评正文未带本 issue 头: %s", body)
	}
}

func TestClusterBriefMembersIncludesHead(t *testing.T) {
	plan := map[string]any{
		"key": "216", "title": "簇头", "surface": "ui", "clusterTag": "ui",
		"cluster": []any{
			map[string]any{"key": "216", "title": "簇头"},
			map[string]any{"key": "215", "title": "簇员"},
		},
	}
	members, tag := clusterBriefMembers(plan, nil)
	if len(members) != 2 || members[0].Key != "216" || members[1].Title != "簇员" {
		t.Fatalf("briefing 簇员不符: %+v", members)
	}
	if tag != "ui" {
		t.Fatalf("聚类标签应为 ui，得 %q", tag)
	}
	if d := clusterDirective(len(members)); !strings.Contains(d, "独立 worktree") || !strings.Contains(d, "commit") {
		t.Fatalf("簇会话指令缺逐 issue 独立 commit 词形: %s", d)
	}
}

func TestIssueCommitShaRequiresIssueCommit(t *testing.T) {
	root := t.TempDir()
	repoDir := filepath.Join(root, "core_system_workservice")
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	run(repoDir, "init", "-b", "main")
	run(repoDir, "config", "user.email", "test@example.com")
	run(repoDir, "config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(repoDir, "a.txt"), []byte("base"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(repoDir, "add", "-A")
	run(repoDir, "commit", "-m", "base")
	run(repoDir, "worktree", "add", filepath.Join(repoDir, "worktrees", "issue-216"), "-b", "agent/issue-216")
	t.Setenv("CORE_DEV_ROOT", root)
	b := &opsRunBridge{}
	if sha := b.issueCommitSha("core_system_workservice", 216); sha != "" {
		t.Fatalf("仅有基线 commit 不得冒充修复落地: %s", sha)
	}
	wt := filepath.Join(repoDir, "worktrees", "issue-216")
	if err := os.WriteFile(filepath.Join(wt, "b.txt"), []byte("fix"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(wt, "add", "-A")
	run(wt, "commit", "-m", "fix: cluster fix #216")
	if sha := b.issueCommitSha("core_system_workservice", 216); sha == "" {
		t.Fatal("锚定 #216 的 worktree commit 应被识别为落地证据")
	}
}
