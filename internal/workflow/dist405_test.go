package workflow

import "testing"

// TestDistTiers #405 发行分包分级单点（标准版 3 默认开 / 2 默认关 / 项目专用不输出）。
func TestDistTiers(t *testing.T) {
	def := StandardDistWorkflows()
	if len(def) != 3 {
		t.Fatalf("标准版默认开启应仅三，得 %v", def)
	}
	for _, n := range []string{"default-task", "builtin-devops-core", "core-system-developer-loop"} {
		if !StandardDistEnabled(n) || DistTier(n) != DistBuiltinDefault {
			t.Fatalf("%s 应 builtin-default 默认开启", n)
		}
	}
	for _, n := range []string{"cored-bug-report", "cored-self-update"} {
		if StandardDistEnabled(n) || DistTier(n) != DistBuiltinOptional {
			t.Fatalf("%s 应 builtin-optional 默认关闭", n)
		}
		if !BuiltinDefaultDisabled(n) {
			t.Fatalf("%s 应命中默认关闭判据（出 schema enabled=false）", n)
		}
	}
	for _, n := range []string{"daily-page-audit", "gh-issue-trigger", "agent-release", "workflow-session-analysis", "batch-incubator", "unheard-name"} {
		if InStandardDist(n) {
			t.Fatalf("%s 不应入标准输出（project 级剔除）", n)
		}
	}
	if !BuiltinDefaultDisabled(BuiltinWorkflowCleanup) {
		t.Fatal("#276 清理工作流默认关闭判据应保留")
	}
}
