// provider_templates.go —— Provider.promptTemplates 装配面（T-ENG-01，provider.md §1：
// 全局提示词模板归位 Provider；Skill=其只读缓存视图）。agentctx 装配器消费侧。
//
// 命中口径：构建 agent 提示词时按用例键（"system"|"verify"|"judge"…）查在册 Provider 的
// spec.promptTemplates——命中即优先注入该模板正文（legacy global-skills 注入段让位）；
// 未命中/未挂文档库=legacy 路径原样兜底（零迁移既有提示词，零翻转）。
package main

import (
	"context"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// providerTemplateLookup 构造 Provider 模板查询函数（装配层注入 agentCtxAssembler；
// nil repo=nil 函数=legacy 兜底零翻转）。零缓存：每次现读 Provider 文档现投。
// 返回形态 (模板正文, 命中)——未命中/损坏原文/缺席一律 (空, false)。
func providerTemplateLookup(repo repository.Repository) func(provider, key string) (string, bool) {
	if repo == nil {
		return nil
	}
	return func(provider, key string) (string, bool) {
		if provider == "" || key == "" {
			return "", false
		}
		o, err := repo.Get(context.Background(), schemelib.KindProvider, "global", provider)
		if err != nil || o == nil {
			return "", false
		}
		templates, ok := scheme.ParseProviderPromptTemplates(o.Content)
		if !ok {
			return "", false
		}
		return scheme.LookupPromptTemplate(templates, key)
	}
}

// providerTemplateForKeys 按 ContextPack 在册 Provider 锚序（确定性名字序）逐个查用例键
// 模板（T-ENG-01——首个命中即注入；多 Provider 各带模板时名字序优先，不并置不排序玩花）。
func providerTemplateForKeys(lookup func(provider, key string) (string, bool), providers []contextidx.ChunkRef, key string) (string, bool) {
	for _, p := range providers {
		if tmpl, ok := lookup(p.Name, key); ok && tmpl != "" {
			return tmpl, true
		}
	}
	return "", false
}
