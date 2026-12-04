// provider_templates_test.go —— T-ENG-01 Provider.promptTemplates 装配面机读锚：
// lookup 命中/兜底 + agentctx 装配段优先于 legacy skills 注入。
package main

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/skill"
)

// stubProviderRepo fakeRepo 变体：Get 命中预置 Provider 原文（其余 ErrNotFound）。
type stubProviderRepo struct {
	fakeRepo
	raw []byte
}

func (s *stubProviderRepo) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	if kind == "Provider" && name == "openai-main" && s.raw != nil {
		return &repository.Object{Kind: kind, Scope: scope, Name: name, ResourceVersion: 1, Content: s.raw}, nil
	}
	return nil, repository.ErrNotFound
}

func TestProviderTemplateLookup(t *testing.T) {
	repo := &stubProviderRepo{raw: []byte(`kind: Provider
metadata: {name: openai-main}
spec:
  kind: openai
  promptTemplates:
    - {name: system, template: "主控模板正文（Provider 声明优先）"}
`)}
	lookup := providerTemplateLookup(repo)
	if got, ok := lookup("openai-main", "system"); !ok || got != "主控模板正文（Provider 声明优先）" {
		t.Fatalf("system 键应命中模板：ok=%v got=%q", ok, got)
	}
	if _, ok := lookup("openai-main", "verify"); ok {
		t.Fatal("未声明键应 miss（legacy 兜底）")
	}
	if _, ok := lookup("nosuch", "system"); ok {
		t.Fatal("未在册 Provider 应 miss")
	}
	if providerTemplateLookup(nil) != nil {
		t.Fatal("nil repo 应返回 nil 查询面（legacy 兜底零翻转）")
	}
}

// TestAgentCtxPromptTemplatePreferred 装配段：命中 Provider 模板 → 注入模板正文且不再落
// legacy global-skills 段；未命中 → legacy skills 段照旧（兜底路径零翻转）。
func TestAgentCtxPromptTemplatePreferred(t *testing.T) {
	pack := func(t *testing.T, tmpl bool) map[string]any {
		t.Helper()
		repo := &stubProviderRepo{raw: []byte(`kind: Provider
metadata: {name: openai-main}
spec:
  promptTemplates:
    - {name: system, template: "主控模板正文（Provider 声明优先）"}
`)}
		ix := contextidx.New(nil, func() []string { return nil })
		ix.UpdateObject(&repository.Object{Kind: "Provider", Scope: "global", Name: "openai-main",
			Content: []byte("kind: Provider\nmetadata: {name: openai-main, scope: global}\nspec:\n  kind: openai\n")})
		a := newAgentCtxAssembler(ix, nil, nil)
		a.ptmpl = providerTemplateLookup(repo)
		if !tmpl {
			a.ptmpl = func(string, string) (string, bool) { return "", false }
		}
		a.skills = func() []skill.Entry {
			return []skill.Entry{{Name: "legacy-skill", Description: "旧技能", Enabled: true, Body: "旧正文"}}
		}
		return a.Pack("Repository/global/core_system_workservice#1", "promptTemplates 面")
	}

	p := pack(t, true)
	if !strings.Contains(p["prompt"].(string), "主控模板正文（Provider 声明优先）") {
		t.Fatal("命中模板应注入 Provider promptTemplates 段")
	}
	if strings.Contains(p["prompt"].(string), "legacy-skill") {
		t.Fatal("命中模板时 legacy skills 段应让位")
	}
	p2 := pack(t, false)
	if !strings.Contains(p2["prompt"].(string), "legacy-skill") {
		t.Fatal("未命中模板应落 legacy skills 段（兜底零翻转）")
	}
}
