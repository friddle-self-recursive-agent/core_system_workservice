package promptrule

import (
	"strings"
	"testing"
)

// 判据（req-ask-answer-ref-conflict-gate）：「回答≠直接落库」规则必须是一段可下发的
// 提示词原文（不是代码分支）——含 ref 比对、冲突条款、拦下与无冲突才 apply 四要素。
func TestAnswerRefConflictRulePrompt(t *testing.T) {
	rule := AnswerRefConflictRule()
	for _, want := range []string{
		"回答≠直接落库",
		"ref 冲突判定",
		"规则文档",
		"现有设计文档",
		"冲突条款",
		"不得产 draft、不得 apply",
		"fromAnswer=true",
		"refCheck={checked:true, conflicts:[]}",
		"/v1/design-docs/draft",
		"/v1/design-docs/apply",
	} {
		if !strings.Contains(rule, want) {
			t.Fatalf("提示词缺关键要素 %q:\n%s", want, rule)
		}
	}
	if strings.Contains(rule, "TODO") || strings.TrimSpace(rule) == "" {
		t.Fatalf("提示词不得为空/占位: %q", rule)
	}
}
