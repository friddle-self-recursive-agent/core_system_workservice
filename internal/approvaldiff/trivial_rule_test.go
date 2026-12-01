package approvaldiff

import (
	"strings"
	"testing"
)

// 2026-12-01 用户令「LLM 判断即可」：琐碎变更由判决 LLM 自判——prompt 必须带该判定指引
// （四类命中=直接放行；字段值变化=不得套用），不做代码侧归一化比对。
func TestTrivialJudgementRuleInPrompt(t *testing.T) {
	r := trivialJudgementRule()
	for _, want := range []string{"琐碎变更", "注释", "resourceVersion", "字段值变化", "risk=low"} {
		if !strings.Contains(r, want) {
			t.Fatalf("判定指引缺关键词 %q: %s", want, r)
		}
	}
	if strings.Contains(r, "归一化") || strings.Contains(r, "哈希") {
		t.Fatal("指引不应引用代码侧归一化（改为 LLM 自判）")
	}
}
