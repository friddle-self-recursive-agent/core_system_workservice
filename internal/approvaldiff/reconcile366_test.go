// reconcile366_test.go —— issue #366 验收锚测：存量已合并 issue 的补关巡检（判据与 #360
// 完全同源、触发面从批次 aftermath 扩展到 judge 拍定时兜底）。
//
// 验收（issue 原文）：#331/#345/#346/#349 实证族——修复 commit 已并入 main、产线版本已
// 越过、judge 却从未回评（comments=0）且永不关闭。机制上线后：
//   1. open ∧ main 有锚定修复 commit ∧ 运行时面有 deploy 实证（或纯仓内产物）→
//      回评【deploy-evidence】+close（一个 judge 拍内完成）；
//   2. 运行时面修复无 deploy 实证 → needs-deploy 词形挂起，不误关（#360 判据同源）；
//   3. 旧号滚出 open 拉批窗口也能被扫到（号段回扫，不受第一页窗口约束）；
//   4. 无法判定（checked=false）=不冒充不误关；数据面失败=留缺口下拍重试；
//   5. 注入面缺席（IssueClose=nil 等）=整段零翻转。
package approvaldiff

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// runs366 deploy 事件 runs 投影桩（词形与 needsdeploy360_test.go 同源——零新词形）。
type runs366 struct{ runs []workflow.RunRecord }

func (s *runs366) State() workflow.RunState { return workflow.RunState{Runs: s.runs} }
func (s *runs366) JoinSnapshotOf(int64) (workflow.ChildOutcomeSnapshot, bool) {
	return workflow.ChildOutcomeSnapshot{}, false
}

// Test366LegacyMergedIssueClosed 存量已合并 issue 的补关闭环（验收 1+3）：主仓锚 run 的
// judge 拍即巡检——#331/#349 词形（main 有修复 commit + deploy 事件实证）→ 回评+关闭，
// 不受 open 拉批窗口约束（号段回扫）。
func Test366LegacyMergedIssueClosed(t *testing.T) {
	fakeGit360(t, "cmd/cored/session_bridge.go\n")
	var commented, closed []string
	r := &Runner{
		Runs: &runs366{runs: []workflow.RunRecord{
			{Run: 9, Type: "GhDeployEvent", DedupKey: "gh-deploy:cored:f7bbb9dffff", Status: "converged"},
		}},
		IssueMergedLookup: func(_ context.Context, repo, key string) (string, bool) {
			if repo != "core_system_workservice" {
				t.Fatalf("repo 词形应为仓名，得 %q", repo)
			}
			switch key {
			case "331":
				return "f7bbb9d", true // 实证族：commit 已并入 main
			case "349":
				return "6b01986", true
			case "345", "346":
				return "", true // 无锚定修复提交（该 issue 词形下）
			default:
				return "", true
			}
		},
		IssueComment: func(_ context.Context, _, key, body string) error {
			commented = append(commented, key+"|"+body)
			return nil
		},
		IssueClose: func(_ context.Context, _, key string) error {
			closed = append(closed, key)
			return nil
		},
	}
	closedKeys := r.ReconcileSweep366(context.Background(), "core_system_workservice", r.IssueComment, r.IssueClose)
	if len(closedKeys) != 1 || closedKeys[0] != "331" {
		t.Fatalf("实证词形 #331 应被回评+关闭（deploy 事件锚 f7bbb9d），得 %v", closedKeys)
	}
	if len(commented) != 1 || len(closed) != 1 {
		t.Fatalf("回评与关闭应逐 issue 各一发，comments=%v closed=%v", commented, closed)
	}
	for _, row := range commented {
		if !strings.Contains(row, "【deploy-evidence】") || !strings.Contains(row, "#366") {
			t.Fatalf("回评应带 deploy-evidence 幂等锚与 #366 词形: %s", row)
		}
	}
	// runner 桥：主仓锚 run 触发同闭环。
	commented, closed = nil, nil
	r.reconcileSweep366(context.Background(), workflow.RunRecord{Run: 7, Involved: "Repository/global/core_system_workservice#366"})
	if len(closed) != 1 || closed[0] != "331" {
		t.Fatalf("runner 桥应承载同一闭环，closed=%v", closed)
	}
}

// Test366RuntimeFaceWithoutDeployEvidenceHolds 运行时面修复无 deploy 实证=needs-deploy
// 挂起，不误关（验收 2——#360 判据同源零分叉）。
func Test366RuntimeFaceWithoutDeployEvidenceHolds(t *testing.T) {
	fakeGit360(t, "internal/workflow/persist.go\n")
	var closed []string
	r := &Runner{
		Runs: &runs366{},
		IssueMergedLookup: func(context.Context, string, string) (string, bool) {
			return "abc1234", true
		},
		IssueClose: func(_ context.Context, _, key string) error {
			closed = append(closed, key)
			return nil
		},
	}
	got := r.ReconcileSweep366(context.Background(), "core_system_workservice", nil, r.IssueClose)
	if len(got) != 0 || len(closed) != 0 {
		t.Fatalf("无 deploy 实证不得关闭（needs-deploy 同款挂起），got=%v closed=%v", got, closed)
	}
}

// Test366UncheckedLookupNoFake 无法判定（checked=false）=不冒充不误关（验收 4）。
func Test366UncheckedLookupNoFake(t *testing.T) {
	fakeGit360(t, "docs/x.md\n")
	var closed []string
	r := &Runner{
		IssueMergedLookup: func(context.Context, string, string) (string, bool) {
			return "", false // git 异常=无法判定
		},
		IssueClose: func(_ context.Context, _, key string) error {
			closed = append(closed, key)
			return nil
		},
	}
	if got := r.ReconcileSweep366(context.Background(), "core_system_workservice", nil, r.IssueClose); len(got) != 0 || len(closed) != 0 {
		t.Fatalf("无法判定不得关闭，got=%v closed=%v", got, closed)
	}
}

// Test366CloseFailureLeavesGap 数据面失败=留缺口下拍重试（不冒充已关）。
func Test366CloseFailureLeavesGap(t *testing.T) {
	fakeGit360(t, "docs/x.md\n")
	r := &Runner{
		IssueMergedLookup: func(context.Context, string, string) (string, bool) {
			return "def5678", true
		},
		IssueClose: func(context.Context, string, string) error { return context.DeadlineExceeded },
	}
	if got := r.ReconcileSweep366(context.Background(), "core_system_workservice", nil, r.IssueClose); len(got) != 0 {
		t.Fatalf("关闭失败不得计入已关，got=%v", got)
	}
}

// Test366AbsentFacesZeroFlip 注入面缺席=整段零翻转（异构环境/单测零外呼）。
func Test366AbsentFacesZeroFlip(t *testing.T) {
	r := &Runner{Runs: &runs366{}}
	if got := r.ReconcileSweep366(context.Background(), "core_system_workservice", nil, nil); got != nil {
		t.Fatalf("IssueClose 缺席应零翻转，got=%v", got)
	}
	// IssueMergedLookup 缺席=判定面缺席，同样零翻转。
	r2 := &Runner{Runs: &runs366{}}
	if got := r2.ReconcileSweep366(context.Background(), "core_system_workservice", nil, nil); got != nil {
		t.Fatalf("IssueMergedLookup 缺席应零翻转，got=%v", got)
	}
	// runner 桥：非 Repository 词形 involved 不进巡检（timer 驱动 run 零仓锚）。
	r3 := &Runner{Runs: &runs366{}, IssueMergedLookup: func(context.Context, string, string) (string, bool) {
		t.Fatal("无仓锚不应触发 git 查询")
		return "", true
	}}
	r3.reconcileSweep366(context.Background(), workflow.RunRecord{Run: 8, Involved: "Workflow/global/gh-issue-trigger"})
}

// Test366NonMainRepoAnchorIsolated 非主仓锚（subagent 融合链闭合面）与主仓词形隔离：
// repo 锚随 involved 走，回评/关闭锚到同仓（跨仓 loop 零串扰——#349 多仓词形零翻转）。
func Test366NonMainRepoAnchorIsolated(t *testing.T) {
	fakeGit360(t, "docs/x.md\n")
	var closedRepo []string
	r := &Runner{
		IssueMergedLookup: func(_ context.Context, repo, key string) (string, bool) {
			if repo != "other_repo" {
				t.Fatalf("repo 词形应随锚，得 %q", repo)
			}
			if key == "12" {
				return "deadbeef", true
			}
			return "", true
		},
		IssueClose: func(_ context.Context, repo, key string) error {
			closedRepo = append(closedRepo, repo+"#"+key)
			return nil
		},
	}
	got := r.ReconcileSweep366(context.Background(), "org/other_repo", nil, r.IssueClose)
	if len(got) != 1 || got[0] != "12" || len(closedRepo) != 1 || closedRepo[0] != "org/other_repo#12" {
		t.Fatalf("非主仓锚应同词形闭环，got=%v closed=%v", got, closedRepo)
	}
}
