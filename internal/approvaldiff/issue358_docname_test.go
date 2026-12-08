package approvaldiff

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// #358 归档报告撞名错链：同一 workflow 的多个 run 不能共用一份 inneragent-report-archive 稿。
func TestIssue358InnerAgentDocNamePerRun(t *testing.T) {
	node := workflow.NodeView{Name: "report-archive", Phase: "Reporting", Op: "archive-report", Executor: "inner"}
	involved := "Workflow/global/builtin-devops-core"
	a := innerAgentDocName(node, workflow.RunRecord{Run: 25499, Involved: involved})
	b := innerAgentDocName(node, workflow.RunRecord{Run: 29283, Involved: involved})
	if a != "inneragent-report-archive-run25499" {
		t.Fatalf("旧 run 名=%q（期望含完整 run 号，截断治愈）", a)
	}
	if b != "inneragent-report-archive-run29283" {
		t.Fatalf("新 run 名=%q（期望含完整 run 号）", b)
	}
	if a == b {
		t.Fatalf("两 run 撞名=%q——首份永久占位会导致后续 run 命中旧稿", a)
	}
}

// opt-40 非归档 op 保持按锚命名（重复派单收敛），不被 #358 改动回归。
func TestIssue358InnerAgentDocNameKeepsAnchorForOthers(t *testing.T) {
	node := workflow.NodeView{Name: "doc-apply", Phase: "Planning", Op: "apply-doc", Executor: "inner"}
	got := innerAgentDocName(node, workflow.RunRecord{Run: 23970, Involved: "DocumentDiff/global/landing-opt-32-approval-preview-effect"})
	// slugKey 40 字符闸照走（docname_slug_test.go 同源口径）。
	if got != "inneragent-doc-apply-documentdiff-global-landing-opt-32-appro" {
		t.Fatalf("非归档 op 应继续按锚命名，得 %q", got)
	}
}
