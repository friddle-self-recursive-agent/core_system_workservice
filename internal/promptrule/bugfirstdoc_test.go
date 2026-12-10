package promptrule

import (
	"strings"
	"testing"
)

// 判据（#448，R-DOC-12 单测锚）：bug 处置文档先行规则必须是一段可下发的提示词原文
// （不是代码分支），且权威词形与 rule_doc.md R-DOC-12 三处一致：
//   - 「文档已核/已修 <doc>」/「文档无需改 <doc>」——核对注记词形；
//   - 「设计文档核对结果」——提单描述句式；
//   - 矛盾=修文档、缺席=先补文档框架——第一步判定口径。
func TestBugFirstDocRulePrompt(t *testing.T) {
	rule := BugFirstDocRule()
	for _, want := range []string{
		"R-DOC-12",
		"先文档、后代码",
		"核对对应域设计文档",
		"矛盾=修文档",
		"缺席=先补文档框架",
		"文档无需改",
		"文档已核/已修",
		"设计文档核对结果",
		"R-ENG-23",
		"core_system_instance",
	} {
		if !strings.Contains(rule, want) {
			t.Fatalf("提示词缺关键要素 %q:\n%s", want, rule)
		}
	}
	if strings.Contains(rule, "TODO") || strings.TrimSpace(rule) == "" {
		t.Fatalf("提示词不得为空/占位: %q", rule)
	}
	// 权威注记词形双形态都在（留痕三段式第②步与提单句式第④步）。
	if !strings.Contains(rule, "文档无需改：<") || !strings.Contains(rule, "文档已核/已修 <") {
		t.Fatalf("注记词形缺尖括号文档占位:\n%s", rule)
	}
}

// 判据（#448 需求 3）：文档分层规则词形——概念层=core_system rule/concepts；实例层=
// core_system_instance runtime/impl；ConnectOps=各 connectops 仓（与 R-ENG-23/R-DOC-5 同源）。
func TestDocLayeringRulePrompt(t *testing.T) {
	rule := DocLayeringRule()
	for _, want := range []string{
		"R-ENG-23",
		"R-DOC-5",
		"core_system",
		"rule/",
		"concepts/",
		"core_system_instance",
		"runtime/",
		"impl/",
		"connectops-",
		"词形同源",
	} {
		if !strings.Contains(rule, want) {
			t.Fatalf("分层规则缺关键要素 %q:\n%s", want, rule)
		}
	}
}
