// needsdeploy360_test.go —— issue #360 验收锚测：close-on-merge 分型（merge≠deploy）。
//
// 验收（issue 原文）：
//   1. 运行时类修复（commit 触碰 internal/workflow|cmd/cored|web/src）在产线未更新期间
//      保持 open（标 needs-deploy）；
//   2. 部署完成后下一拍自动回评+关闭，不再 reopen；
//   3. 纯仓内产物（文档/测试）维持 #259 merge 即关现状（零翻转）；
//   4. reopen 洗牌抑制：needs-deploy 挂起项被重开 → judge 词面明示重派在途同链。
package approvaldiff

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// fakeGit360 commit 文件集取证桩（git show --name-only 词形——#360 分型判据源；
// gitBounded 以 `git -C <dir> show …` 调用——扫描参数表定位 show，不按下标）。
func fakeGit360(t *testing.T, show string) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "core_system_workservice"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	git := filepath.Join(bin, "git")
	script := "#!/bin/sh\n" +
		"for a in \"$@\"; do\n" +
		"  if [ \"$a\" = \"show\" ]; then printf " + quoteSh360(show) + "\n" +
		"    exit 0\n" +
		"  fi\n" +
		"done\n" +
		"exit 1\n"
	if err := os.WriteFile(git, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CORE_DEV_ROOT", root)
	t.Setenv("PATH", bin)
}

func quoteSh360(s string) string {
	return "\"" + strings.ReplaceAll(strings.ReplaceAll(s, "\\", "\\\\"), "\"", "\\\"") + "\""
}

// deployRuns360 deploy 事件 runs 投影桩（Type=GhDeployEvent + dedup=gh-deploy:<kind>:<commit>）。
type deployRuns360 struct{ runs []workflow.RunRecord }

func (s *deployRuns360) State() workflow.RunState { return workflow.RunState{Runs: s.runs} }
func (s *deployRuns360) JoinSnapshotOf(int64) (workflow.ChildOutcomeSnapshot, bool) {
	return workflow.ChildOutcomeSnapshot{}, false
}

// Test360RuntimeFaceTouched 运行时面分型判据：触碰 internal/workflow|cmd/cored|web/src
// 任一前缀=touched；纯文档/测试 commit 不触碰；git 查不了=checked=false 不冒充结论。
func Test360RuntimeFaceTouched(t *testing.T) {
	fakeGit360(t, "internal/workflow/run.go\ncmd/cored/main.go\n")
	if touched, checked := commitTouchesRuntimeFaces(context.Background(), "core_system_workservice", "abc1234"); !checked || !touched {
		t.Fatalf("触碰运行时面应判真，得 touched=%v checked=%v", touched, checked)
	}
	fakeGit360(t, "docs/architecture.md\ninternal/approvaldiff/needsdeploy360_test.go\n")
	if touched, checked := commitTouchesRuntimeFaces(context.Background(), "core_system_workservice", "abc1234"); !checked || touched {
		t.Fatalf("纯仓内产物不应触碰运行时面，得 touched=%v checked=%v", touched, checked)
	}
	// 目录前缀词形：internal/workflowx 不算（防前缀吞并邻名）。
	fakeGit360(t, "internal/workflowx/other.go\n")
	if touched, checked := commitTouchesRuntimeFaces(context.Background(), "core_system_workservice", "abc1234"); !checked || touched {
		t.Fatalf("邻名目录不应触碰，得 touched=%v checked=%v", touched, checked)
	}
	// 无检出=无法判定（不冒充）。
	if _, checked := commitTouchesRuntimeFaces(context.Background(), "missing_repo", "abc1234"); checked {
		t.Fatal("无本机检出应 checked=false")
	}
	// 文件集判据导出面同口径。
	if !NeedsDeployByFiles([]string{"web/src/core/api.js"}) || NeedsDeployByFiles([]string{"docs/x.md"}) {
		t.Fatal("NeedsDeployByFiles 分型词面不一致")
	}
}

// Test360NeedsDeployHoldsClose 运行时类修复在产线未更新期间保持 open（标 needs-deploy）：
// merged commit 触碰运行时面且无 deploy 实证 → 回评待办+打标签，不关闭（验收 1）。
func Test360NeedsDeployHoldsClose(t *testing.T) {
	fakeGit360(t, "internal/workflow/persist.go\n")
	var closed, commented, labeled []string
	r := &Runner{
		Runs: &deployRuns360{},
		IssueMergedLookup: func(context.Context, string, string) (string, bool) {
			return "abc1234", true
		},
		IssueClose: func(_ context.Context, _, key string) error {
			closed = append(closed, key)
			return nil
		},
		IssueComment: func(_ context.Context, _, key, body string) error {
			commented = append(commented, key+"|"+body)
			return nil
		},
		IssueLabel: func(_ context.Context, _, key, label string) error {
			labeled = append(labeled, key+"|"+label)
			return nil
		},
	}
	st := r.handlingStatuses(context.Background(),
		workflow.RunRecord{Run: 1, Involved: "Repository/global/core_system_workservice#360"}, []string{"360"})
	s := st["360"]
	if !s.Merged || s.MergedCommit != "abc1234" {
		t.Fatalf("merged 判据应命中，得 %+v", s)
	}
	if !s.NeedsDeploy || s.MergedClosed {
		t.Fatalf("运行时类修复应标 needs-deploy 且不关闭，得 %+v", s)
	}
	if len(closed) != 0 {
		t.Fatalf("产线未更新期间不得关闭 issue，closed=%v", closed)
	}
	if len(commented) != 1 || !strings.Contains(commented[0], "needs-deploy") || !strings.Contains(commented[0], "abc1234") {
		t.Fatalf("应回评 needs-deploy 待办词形（锚定 commit），comments=%v", commented)
	}
	if len(labeled) != 1 || labeled[0] != "360|needs-deploy" {
		t.Fatalf("应打 needs-deploy 标签，labels=%v", labeled)
	}
}

// Test360DeployEvidenceReleasesClose 部署完成后下一拍自动回评+关闭（验收 2）：
// GhDeployEvent 锚定该 commit（dedup 尾段前缀匹配）→ 原关闭路放行。
func Test360DeployEvidenceReleasesClose(t *testing.T) {
	fakeGit360(t, "cmd/cored/main.go\n")
	var closed []string
	r := &Runner{
		Runs: &deployRuns360{runs: []workflow.RunRecord{
			{Run: 9, Type: "GhDeployEvent", DedupKey: "gh-deploy:cored:abc1234ffff", Status: "converged"},
		}},
		IssueMergedLookup: func(context.Context, string, string) (string, bool) {
			return "abc1234", true
		},
		IssueClose: func(_ context.Context, _, key string) error {
			closed = append(closed, key)
			return nil
		},
	}
	st := r.handlingStatuses(context.Background(),
		workflow.RunRecord{Run: 2, Involved: "Repository/global/core_system_workservice#360"}, []string{"360"})
	s := st["360"]
	if !s.NeedsDeployed || s.NeedsDeploy {
		t.Fatalf("deploy 实证应放行关闭，得 %+v", s)
	}
	if len(closed) != 1 || closed[0] != "360" {
		t.Fatalf("部署完成后应自动关闭，closed=%v", closed)
	}
	// commit 不匹配=无实证（不冒充已部署）。
	r2 := &Runner{
		Runs: &deployRuns360{runs: []workflow.RunRecord{
			{Run: 9, Type: "GhDeployEvent", DedupKey: "gh-deploy:cored:ffffff0", Status: "converged"},
		}},
		IssueMergedLookup: func(context.Context, string, string) (string, bool) { return "abc1234", true },
		IssueClose:        func(context.Context, string, string) error { t.Fatal("无 deploy 实证不得关闭"); return nil },
	}
	st2 := r2.handlingStatuses(context.Background(),
		workflow.RunRecord{Run: 3, Involved: "Repository/global/core_system_workservice#360"}, []string{"360"})
	if !st2["360"].NeedsDeploy {
		t.Fatalf("commit 不匹配应保持 needs-deploy，得 %+v", st2["360"])
	}
}

// Test360PureInRepoStillClosesOnMerge 纯仓内产物（文档/测试）维持 #259 现状（验收 3 零翻转）。
func Test360PureInRepoStillClosesOnMerge(t *testing.T) {
	fakeGit360(t, "docs/architecture.md\ninternal/approvaldiff/x_test.go\n")
	var closed []string
	r := &Runner{
		Runs: &deployRuns360{},
		IssueMergedLookup: func(context.Context, string, string) (string, bool) {
			return "def5678", true
		},
		IssueClose: func(_ context.Context, _, key string) error {
			closed = append(closed, key)
			return nil
		},
	}
	st := r.handlingStatuses(context.Background(),
		workflow.RunRecord{Run: 4, Involved: "Repository/global/core_system_workservice#259"}, []string{"259"})
	if st["259"].NeedsDeploy || !st["259"].MergedClosed {
		t.Fatalf("纯仓内产物应走 #259 原关闭路，得 %+v", st["259"])
	}
	if len(closed) != 1 || closed[0] != "259" {
		t.Fatalf("merge 即关现状保留，closed=%v", closed)
	}
}

// Test360ReopenShuffleSuppressed reopen 洗牌抑制（验收 4）：needs-deploy 挂起项被重开 →
// status=needs-deploy-reopened，briefing 明示优先重派在途同链而非重新全量判定。
func Test360ReopenShuffleSuppressed(t *testing.T) {
	fakeGit360(t, "internal/workflow/persist.go\n")
	r := &Runner{
		Runs: &deployRuns360{},
		IssueMergedLookup: func(context.Context, string, string) (string, bool) {
			return "abc1234", true
		},
		IssueClose: func(context.Context, string, string) error { return nil },
	}
	st := r.handlingStatuses(context.Background(),
		workflow.RunRecord{Run: 5, Involved: "Repository/global/core_system_workservice#360"}, []string{"360"})
	if !st["360"].NeedsDeploy {
		t.Fatalf("重开+运行时面无实证仍应挂起，得 %+v", st["360"])
	}
	st["360"].Reopened = true // 重开事件（REST 读面——单测直注）
	markNeedsDeployReopened(st)
	if st["360"].Status != "needs-deploy-reopened" {
		t.Fatalf("重开+挂起应标 needs-deploy-reopened，得 %+v", st["360"])
	}
	batch := []byte(`[{"key":"360","title":"close-on-merge"}]`)
	out := string(annotateIssueBatch(batch, st))
	if !strings.Contains(out, "重派在途同链") || !strings.Contains(out, "重新全量判定") {
		t.Fatalf("briefing 应明示重派在途同链抑制词形:\n%s", out)
	}
}

// Test360NeedsDeployBriefingAnnotated needs-deploy 挂起词面进 judge briefing（可读可审计）。
func Test360NeedsDeployBriefingAnnotated(t *testing.T) {
	batch := []byte(`[{"key":"360","title":"a"},{"key":"361","title":"b"}]`)
	states := map[string]*issueHandlingState{
		"360": {Key: "360", Merged: true, MergedCommit: "abc1234", NeedsDeploy: true, Handled: true, Status: "merged"},
		"361": {Key: "361", Status: "open"},
	}
	out := string(annotateIssueBatch(batch, states))
	if !strings.Contains(out, "needs-deploy") || !strings.Contains(out, "产线无换装实证") || !strings.Contains(out, "deploy 待办") {
		t.Fatalf("needs-deploy 词面应明示挂起语义:\n%s", out)
	}
}

// Test360DeployEvidenceWordForm GhDeployEvent 词形解析单点（发词方 cmd/cored 与读词方
// 同源——词形漂移即测试红）；dedup 缺 commit 尾段时以 Relations.Commits 兜底匹配。
func Test360DeployEvidenceWordForm(t *testing.T) {
	if _, _, ok := ghDeployEvent360(workflow.RunRecord{Type: "GhDeployEvent", DedupKey: "gh-deploy:redis:abc"}); ok {
		t.Fatal("非运行时面 kind 不得冒充 deploy 证据")
	}
	if _, _, ok := ghDeployEvent360(workflow.RunRecord{Type: "GhIssueEvent", DedupKey: "gh-deploy:cored:abc"}); ok {
		t.Fatal("非 GhDeployEvent 类型不得冒充 deploy 证据")
	}
	k, c, ok := ghDeployEvent360(workflow.RunRecord{Type: "GhDeployEvent", DedupKey: "gh-deploy:cored:abc1234ffff"})
	if !ok || k != "cored" || !sameCommit360(c, "abc1234") {
		t.Fatalf("词形解析应命中 cored/abc1234，得 k=%q c=%q ok=%v", k, c, ok)
	}
	// 旧词形兜底：dedup 无 commit 尾段 → Relations.Commits 匹配。
	runs := &deployRuns360{runs: []workflow.RunRecord{{
		Type: "GhDeployEvent", DedupKey: "gh-deploy:console",
		Relations: workflow.RunRelations{Commits: []workflow.RunCommitRef{{SHA: "abc1234ffffffff"}}},
	}}}
	if ok, _, _ := DeployEvidenceFor(runs, "abc1234"); !ok {
		t.Fatal("旧词形兜底（Relations.Commits 匹配）应命中")
	}
}
