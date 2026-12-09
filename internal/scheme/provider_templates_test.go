// provider_templates_test.go —— T-ENG-01 Provider.promptTemplates 声明面+查询机读锚。
package scheme

import "testing"

func TestParseProviderPromptTemplates(t *testing.T) {
	raw := []byte(`kind: Provider
metadata:
  name: openai-main
spec:
  kind: openai
  promptTemplates:
    - name: system
      template: "你是 core-system 研发主控，输出克制。"
      appliesTo: {model: high}
    - name: judge
      template: "按 autoCriteria 判决，输出 verdict 行。"
`)
	tpl, ok := ParseProviderPromptTemplates(raw)
	if !ok || len(tpl) != 2 {
		t.Fatalf("应投影 2 条模板：ok=%v n=%d", ok, len(tpl))
	}
	if got, hit := LookupPromptTemplate(tpl, "system"); !hit || got != "你是 core-system 研发主控，输出克制。" {
		t.Fatalf("system 键应命中：hit=%v got=%q", hit, got)
	}
	if _, hit := LookupPromptTemplate(tpl, "verify"); hit {
		t.Fatal("verify 键未声明不应命中")
	}

	// 无声明=零投影不冒充空声明。
	if _, ok := ParseProviderPromptTemplates([]byte("kind: Provider\nspec:\n  kind: openai\n")); ok {
		t.Fatal("无 promptTemplates 声明应 ok=false")
	}
	// 损坏原文=诚实降级。
	if _, ok := ParseProviderPromptTemplates([]byte("\t\t{{{")); ok {
		t.Fatal("损坏原文应 ok=false")
	}
}
