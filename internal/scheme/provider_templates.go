// provider_templates.go —— Provider spec.promptTemplates 声明面（T-ENG-01，provider.md
// §1 五要素——全局提示词模板归位 Provider；Skill=其只读缓存视图，skill.md）。
//
// 声明词形（scheme.yaml Provider spec）：
//
//	promptTemplates: "?[]{name: string, template: string, appliesTo: ?map}"
//
// 引擎消费（最小可行面）：装配侧（cmd/cored agentctx 装配器）构建提示词时，若目标
// Provider.promptTemplates 存在命中用例键（name=="system"|"verify"|"judge" 等）的模板，
// 优先于 legacy skill/提示词注入段；未命中=legacy 路径原样兜底（不迁移既有提示词）。
//
// 本件只做声明→结构的解析投影（写路径 scheme 校验闸门承担形态合法性；Provider 对象是
// 文档库文档——原文 yaml 现读现投，零缓存）。
package scheme

import (
	"gopkg.in/yaml.v3"
)

// PromptTemplate Provider spec.promptTemplates 行（T-ENG-01 provider.md §1）。
type PromptTemplate struct {
	Name      string            `yaml:"name" json:"name"`                               // 用例键（system/verify/judge…——装配侧按键命中）
	Template  string            `yaml:"template" json:"template"`                       // 模板正文（原样注入，不解释语义）
	AppliesTo map[string]string `yaml:"appliesTo,omitempty" json:"appliesTo,omitempty"` // 适用约束（如 provider/model 词形——透传消费侧解释）
}

// providerTemplatesDecl Provider 文档原文的最小解析形态（只取 promptTemplates——不解析
// 整个 Provider 契约，skill_deposit.go 的 providerSpecConnector 同款口径）。
type providerTemplatesDecl struct {
	Spec struct {
		PromptTemplates []PromptTemplate `yaml:"promptTemplates"`
	} `yaml:"spec"`
}

// ParseProviderPromptTemplates Provider 文档原文 → promptTemplates 投影（T-ENG-01）。
// 无声明/损坏原文=ok=false（零投影不冒充空声明）。零缓存：每次现读现投。
func ParseProviderPromptTemplates(content []byte) ([]PromptTemplate, bool) {
	var doc providerTemplatesDecl
	if err := yaml.Unmarshal(content, &doc); err != nil {
		return nil, false
	}
	if len(doc.Spec.PromptTemplates) == 0 {
		return nil, false
	}
	return doc.Spec.PromptTemplates, true
}

// LookupPromptTemplate 模板表按用例键命中（name 精确匹配——装配侧的 use-case key；
// 命中返回模板正文）。未命中=空串（调用方走 legacy 兜底路径）。
func LookupPromptTemplate(templates []PromptTemplate, key string) (string, bool) {
	if key == "" {
		return "", false
	}
	for _, t := range templates {
		if t.Name == key {
			return t.Template, true
		}
	}
	return "", false
}
