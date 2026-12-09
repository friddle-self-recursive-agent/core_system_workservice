// issue367_test.go —— 收敛不闭合验收锚测：已合并+产线已部署的 issue → judge 回评
// 【deploy-evidence】→ close，一次即止；未合并 → 维持 fix/defer 既有词形。
//
// 现场（2026-12-08）：#364/#365/#366 修复链第三轮 Executing（runs 29616-29624），
// 每小时 timer 父 run involved=Workflow/global/gh-issue-trigger，旧 handlingStatuses 取
// involved 末段当仓名 → merged 事实闸（#259 MainIssueFixCommit）与 #129 回评判据对
// 「gh-issue-trigger」查证必 checked=false → 状态全 open → judge 判 fix 重派。
package approvaldiff

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// fakeGit367 git 桩：show（触碰面取证）与 merge-base --is-ancestor（版本探针负/正判据）
// 双词形；ancestorExit 控制 merge-base 退出码（0=修复 commit 是产线 commit 祖先）。
func fakeGit367(t *testing.T, show string, ancestorExit int) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "core_system_workservice"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	git := filepath.Join(bin, "git")
	script := "#!/bin/sh\n" +
		"seen_base=0\n" +
		"for a in \"$@\"; do\n" +
		"  if [ \"$a\" = \"show\" ]; then printf " + quoteSh360(show) + "\n    exit 0\n  fi\n" +
		"  if [ \"$a\" = \"merge-base\" ]; then seen_base=1; fi\n" +
		"done\n" +
		"if [ \"$seen_base\" = \"1\" ]; then exit " + fmt.Sprint(ancestorExit) + "\nfi\n" +
		"exit 1\n"
	if err := os.WriteFile(git, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CORE_DEV_ROOT", root)
	t.Setenv("PATH", bin)
}

func issue367Runner(repo repository.Repository, prodCommit string, mergedSHA string, closed *[]string, commented *[]string, labeled *[]string) *Runner {
	rec := func(slot *[]string) func(_ context.Context, _, key, body string) error {
		return func(_ context.Context, _, key, body string) error {
			*slot = append(*slot, key+"|"+body)
			return nil
		}
	}
	r := &Runner{
		G:               &Generator{Repo: repo, Logf: func(string, ...any) {}},
		Repo:            repo,
		Runs:            &deployRuns360{},
		ProdBuildCommit: prodCommit,
		IssueMergedLookup: func(context.Context, string, string) (string, bool) {
			if mergedSHA == "" {
				return "", true // checked=true 且 sha 空=main 上确实没有已合入修复
			}
			return mergedSHA, true
		},
		IssueClose: func(_ context.Context, _, key string) error {
			*closed = append(*closed, key)
			return nil
		},
	}
	if commented != nil {
		r.IssueComment = rec(commented)
	}
	if labeled != nil {
		r.IssueLabel = func(_ context.Context, _, key, label string) error {
			*labeled = append(*labeled, key+"|"+label)
			return nil
		}
	}
	return r
}

// timerRun367 timer 驱动父 run 词形（现场 run=29613 实证 involved=Workflow/global/gh-issue-trigger）。
func timerRun367(run int64) workflow.RunRecord {
	return workflow.RunRecord{Run: run, Workflow: "gh-issue-trigger",
		Involved: "Workflow/global/gh-issue-trigger"}
}

// Test367MergedDeployedClosesOnce 已合并+产线版本实证（buildCommit 含修复 commit）→
// 处理状态 merged+needsDeployed、回评【deploy-evidence】、close 一次、计划项被剔除（不重派）。
func Test367MergedDeployedClosesOnce(t *testing.T) {
	// 修复 commit 触碰运行时面（internal/workflow）——走 #360 分型闸。
	fakeGit367(t, "internal/workflow/persist.go\n", 0) // merge-base 0=产线 commit 已含修复
	repo := &issueRepoFakeRepo{obj: &repository.Object{
		Kind: "Workflow", Scope: "global", Name: "gh-issue-trigger",
		Content: []byte(issueRepoWorkflowYAML),
	}}
	var closed, commented, labeled []string
	r := issue367Runner(repo, "e9ebb3fabc1234", "a63ad738", &closed, &commented, &labeled)

	st := r.handlingStatuses(context.Background(), timerRun367(29613), []string{"364"})
	s := st["364"]
	if !s.Merged || s.MergedCommit != "a63ad738" {
		t.Fatalf("merged 事实应命中，得 %+v", s)
	}
	if !s.NeedsDeployed || s.NeedsDeploy {
		t.Fatalf("产线版本实证应放行关闭（needsDeployed），得 %+v", s)
	}
	if s.Status != "merged" || !s.MergedClosed {
		t.Fatalf("status=merged 且已关闭，得 %+v", s)
	}
	if len(closed) != 1 || closed[0] != "364" {
		t.Fatalf("应恰好关闭一次，closed=%v", closed)
	}
	if len(commented) != 1 || !strings.Contains(commented[0], "【deploy-evidence】") ||
		!strings.Contains(commented[0], "e9ebb3fabc1234") || !strings.Contains(commented[0], "a63ad738") {
		t.Fatalf("应回评 deploy-evidence 实证词形（锚定产线+修复 commit），comments=%v", commented)
	}
	if len(labeled) != 0 {
		t.Fatalf("放行关闭不得打 needs-deploy 标签，labels=%v", labeled)
	}
	// judge 计划闸：merged 项从计划剔除——即使 judge LLM 判 fix 也不建子 run（不重派）。
	items := []planItem{{Key: "364", Action: "fix"}, {Key: "999", Action: "fix"}}
	got, dropped := dropMergedItems(items, st)
	if dropped != 1 || len(got) != 1 || got[0].Key != "999" {
		t.Fatalf("已合入项应从计划剔除，dropped=%d got=%v", dropped, got)
	}
	// 防越轨闸兜底：即便剔除前，handled 项判 fix 无 re-fix 理由也机械收敛 defer。
	if n := guardHandledFixes([]planItem{{Key: "364", Action: "fix", Reason: ""}}, st); n != 1 {
		t.Fatalf("handled 项判 fix 应被机械收敛 defer，n=%d", n)
	}
}

// Test367NeedsDeployHoldWhenProdBehind 已合并但产线落后（buildCommit 不含修复 commit）→
// needs-deploy 挂起：回评待办+打标签，不关闭（不冒充实证）。
func Test367NeedsDeployHoldWhenProdBehind(t *testing.T) {
	fakeGit367(t, "cmd/cored/main.go\n", 1) // merge-base 1=修复 commit 不是产线 commit 祖先
	repo := &issueRepoFakeRepo{obj: &repository.Object{
		Kind: "Workflow", Scope: "global", Name: "gh-issue-trigger",
		Content: []byte(issueRepoWorkflowYAML),
	}}
	var closed, commented, labeled []string
	r := issue367Runner(repo, "0ldc0mm1", "a63ad738", &closed, &commented, &labeled)
	st := r.handlingStatuses(context.Background(), timerRun367(1), []string{"364"})
	s := st["364"]
	if !s.NeedsDeploy || s.NeedsDeployed || s.MergedClosed {
		t.Fatalf("产线落后应 needs-deploy 挂起，得 %+v", s)
	}
	if len(closed) != 0 {
		t.Fatalf("挂起期间不得关闭，closed=%v", closed)
	}
	if len(commented) != 1 || !strings.Contains(commented[0], "needs-deploy") {
		t.Fatalf("应回评 needs-deploy 待办词形，comments=%v", commented)
	}
	if len(labeled) != 1 || labeled[0] != "364|needs-deploy" {
		t.Fatalf("应打 needs-deploy 标签，labels=%v", labeled)
	}
}

// Test367NotMergedStaysFixable 未合并（main 无修复提交）→ 状态 open、不关闭、
// fix 计划项原样保留（未合并 → 维持 fix/defer 既有词形，零翻转）。
func Test367NotMergedStaysFixable(t *testing.T) {
	fakeGit367(t, "internal/workflow/x.go\n", 1)
	repo := &issueRepoFakeRepo{obj: &repository.Object{
		Kind: "Workflow", Scope: "global", Name: "gh-issue-trigger",
		Content: []byte(issueRepoWorkflowYAML),
	}}
	var closed, commented, labeled []string
	r := issue367Runner(repo, "e9ebb3fabc1234", "", &closed, &commented, &labeled)
	st := r.handlingStatuses(context.Background(), timerRun367(2), []string{"366"})
	s := st["366"]
	if s.Merged || s.Handled || s.NeedsDeploy || s.Status != "open" {
		t.Fatalf("未合并应保持 open 可派，得 %+v", s)
	}
	if len(closed) != 0 || len(commented) != 0 || len(labeled) != 0 {
		t.Fatalf("未合并不得有任何关闭/回评/标签副作用，closed=%v commented=%v labeled=%v", closed, commented, labeled)
	}
	items := []planItem{{Key: "366", Action: "fix"}}
	if n := guardHandledFixes(items, st); n != 0 {
		t.Fatalf("open 项不得被防重闸收敛，n=%d", n)
	}
	got, dropped := dropMergedItems(items, st)
	if dropped != 0 || len(got) != 1 {
		t.Fatalf("未合并项不得从计划剔除，dropped=%d got=%v", dropped, got)
	}
}

// Test367HandlingIssueRepoRepoDerived 仓解析口径：timer 父 run 按 workflow 声明解析仓名，
// 不再把 workflow 名（gh-issue-trigger）当仓名查证（根因回归锚）。
func Test367HandlingIssueRepoRepoDerived(t *testing.T) {
	repo := &issueRepoFakeRepo{obj: &repository.Object{
		Kind: "Workflow", Scope: "global", Name: "gh-issue-trigger",
		Content: []byte(issueRepoWorkflowYAML),
	}}
	r := &Runner{G: &Generator{Repo: repo, Logf: func(string, ...any) {}}, Repo: repo}
	ctx := context.Background()
	if got := r.handlingIssueRepo(ctx, timerRun367(3)); got != "core_system_workservice" {
		t.Fatalf("timer 父 run 应按 workflow 声明解析仓名，得 %q", got)
	}
	if got := r.handlingIssueRepo(ctx, workflow.RunRecord{Run: 4, Involved: "Repository/global/core_system_workservice#364"}); got != "core_system_workservice" {
		t.Fatalf("Repository 锚应取 involved 末段，得 %q", got)
	}
	// 声明面与对象库都缺席：诚实回落 involved 末段（单测/异构零翻转，不静默空仓）。
	bare := &Runner{G: &Generator{Logf: func(string, ...any) {}}}
	if got := bare.handlingIssueRepo(ctx, timerRun367(5)); got != "gh-issue-trigger" {
		t.Fatalf("无声明应回落 involved 末段，得 %q", got)
	}
}

// Test367MainIssueFixCommitUsesResolver MainIssueFixCommit 解析收口：--code-repo 装配映射
// （ResolveRepoDir）优先——仓名映射到非缺省约定目录时不再 checked=false 静默失灵。
func Test367MainIssueFixCommitUsesResolver(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "mapped-checkout")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	prev := repoDirResolver
	SetRepoDirResolver(func(name string) (string, bool) {
		if name == "core_system_workservice" {
			return dir, true
		}
		return "", false
	})
	t.Cleanup(func() { repoDirResolver = prev })
	bin := t.TempDir()
	git := filepath.Join(bin, "git")
	script := "#!/bin/sh\n" +
		"for a in \"$@\"; do\n" +
		"  if [ \"$a\" = \"log\" ]; then printf \"a63ad738\\tfix: ux 回归 #364\\n\"; exit 0; fi\n" +
		"done\nexit 1\n"
	if err := os.WriteFile(git, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("HOME", root) // 缺省约定目录缺席——只有装配映射可解析
	sha, checked := MainIssueFixCommit(context.Background(), "core_system_workservice", "364")
	if !checked || sha != "a63ad738" {
		t.Fatalf("装配映射应被使用，得 sha=%q checked=%v", sha, checked)
	}
	if _, checked := MainIssueFixCommit(context.Background(), "unknown_repo", "1"); checked {
		t.Fatal("映射缺席仓应 checked=false（不冒充结论）")
	}
}
