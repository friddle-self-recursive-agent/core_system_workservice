// zerocommit330_test.go —— 收敛零 commit 闸验收（issue #330 判据②：bug 类修复子链绿必须
// commit 佐证；零 commit 不冒充 converged）。
//
// 三个锚：①子链（issue 锚+developer develop 节点）收束时零关联 commit → 显式 failed +
// [zero-commit-gap] 行，不落 converged；②commit 佐证在册 → 正常 converged（零翻转）；
// ③非 bug 类（无 issue 锚）链零翻转——闸不误杀部署/巡检/文档链。
package workflow

import (
	"strings"
	"testing"
)

// seedZeroCommitRun 白盒种一条子链 run（delivery_test 同款范式）。
func seedZeroCommitRun(runs *RunLog, run RunRecord) {
	runs.mu.Lock()
	defer runs.mu.Unlock()
	if run.Phases == nil {
		run.Phases = []string{"Idle", "Executing", "Verifying", "Reporting", "Feedback"}
	}
	runs.ring = append(runs.ring, run)
}

func zeroCommitFixChildRun() RunRecord {
	return RunRecord{
		Run: 3301, ParentRun: 900, Workflow: "builtin-devops-core", SpecSource: SpecObject,
		Involved: "Repository/friddle-self-recursive-agent/core_system_workservice#319",
		Phases:   []string{"Idle", "Executing", "Verifying", "Reporting", "Feedback"},
		Phase:    "Feedback", Status: RunRunning,
		Nodes: []NodeView{
			{Name: "developer-system", Phase: "Executing", Unit: "service", Service: "developer-system", Op: "develop"},
			{Name: "verify", Phase: "Verifying", Unit: "service", Service: "developer-system", Op: "acceptance"},
		},
	}
}

// 判据②主锚：零 commit 修复子链收束 → failed + [zero-commit-gap]，不冒充 converged。
func TestZeroCommitGapBlocksChildConverged(t *testing.T) {
	runs := NewRunLog(nil)
	seedZeroCommitRun(runs, zeroCommitFixChildRun())
	if n := runs.Advance(); n != 0 {
		t.Fatalf("零 commit 缺口收束拍应零迁移计数，得 %d", n)
	}
	r := runAt(runs, 0)
	if r.Status != RunFailed || r.Phase != "Feedback" {
		t.Fatalf("零 commit 子链应显式 failed（不 converged），得 {phase=%s,status=%s}", r.Phase, r.Status)
	}
	found := false
	for _, h := range r.History {
		if h.On == "zero-commit-gap" && strings.Contains(h.Note, "[zero-commit-gap]") && strings.Contains(h.Note, "#319") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("应落 zero-commit-gap 轨迹行（带 issue 锚与缺口词形），得 %v", runHistoryOn(r))
	}
	if strings.Contains(strings.Join(runHistoryOn(r), ","), "converged") {
		t.Fatalf("零 commit 子链不得落 converged 行: %v", runHistoryOn(r))
	}
}

// commit 佐证在册（service 桥 collectBranchCommits 已提取挂入）→ 正常 converged，零翻转。
func TestCommitEvidenceAllowsChildConverged(t *testing.T) {
	runs := NewRunLog(nil)
	run := zeroCommitFixChildRun()
	run.Relations.Commits = []RunCommitRef{{SHA: "abc1234", Message: "fix(#319): 真修"}}
	seedZeroCommitRun(runs, run)
	if n := runs.Advance(); n != 0 {
		t.Fatalf("正常收束拍应零迁移计数，得 %d", n)
	}
	r := runAt(runs, 0)
	if r.Status != RunConverged {
		t.Fatalf("有 commit 佐证应正常 converged，得 %s", r.Status)
	}
	converged := false
	for _, h := range r.History {
		if h.On == "converged" {
			converged = true
		}
	}
	if !converged {
		t.Fatalf("正常收束应落 converged 行: %v", runHistoryOn(r))
	}
}

// 非 bug 类（involved 无 issue 锚）零翻转：闸不作用，照旧收敛（部署/巡检/文档链不误杀）。
func TestZeroCommitGateSkipsNonIssueChains(t *testing.T) {
	runs := NewRunLog(nil)
	run := zeroCommitFixChildRun()
	run.Involved = "Workflow/global/builtin-devops-core" // 无 issue 锚
	seedZeroCommitRun(runs, run)
	if n := runs.Advance(); n != 0 {
		t.Fatalf("收束拍应零迁移计数，得 %d", n)
	}
	if r := runAt(runs, 0); r.Status != RunConverged {
		t.Fatalf("非 issue 锚链应零翻转照旧 converged，得 %s", r.Status)
	}
}
