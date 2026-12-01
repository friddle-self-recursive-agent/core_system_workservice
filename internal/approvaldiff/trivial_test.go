package approvaldiff

import "testing"

// 2026-12-01 用户令「judge 自己判断后直接放行」：琐碎差异（注释/空白/resourceVersion）归一化后全等。
func TestTrivialNormalize(t *testing.T) {
	base := "apiVersion: core/v1\nkind: Workflow\nmetadata:\n  name: wf\n  resourceVersion: 3\n# 旧注释\nspec:\n  enabled: false\n"
	cand := "apiVersion: core/v1\nkind: Workflow\nmetadata:\n  name: wf\n\n# 审批判决通路验证稿（ops_core_inner_agent）\nspec:   \n  enabled: false\n"
	if trivialNormalize(base) != trivialNormalize(cand) {
		t.Fatalf("应判琐碎（仅注释/空白/resourceVersion）:\nbase=%q\ncand=%q", trivialNormalize(base), trivialNormalize(cand))
	}
	real := "apiVersion: core/v1\nkind: Workflow\nmetadata:\n  name: wf\nspec:\n  enabled: true\n"
	if trivialNormalize(base) == trivialNormalize(real) {
		t.Fatal("字段值变更不得判琐碎")
	}
}
