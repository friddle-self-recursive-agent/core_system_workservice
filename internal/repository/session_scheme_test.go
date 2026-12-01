package repository

import (
	"context"
	"strings"
	"testing"
)

// #137 三段 scheme：默认可视可编辑 + 边界校验（S1/S3 禁 composer、S1 可改文档、S3 只读）。
func TestDefaultSessionSchemeThreeStages(t *testing.T) {
	s := DefaultSessionScheme()
	if err := ValidateSessionScheme(s); err != nil {
		t.Fatalf("默认 scheme 应合法：%v", err)
	}
	want := map[string]string{"s1": "背景装配", "s2": "任务执行", "s3": "整理复盘"}
	for _, st := range s {
		if want[st.ID] != st.Label {
			t.Fatalf("%s label=%q want %q", st.ID, st.Label, want[st.ID])
		}
	}
	if s[0].Composer != "off" || !s[0].CanEditDoc {
		t.Fatalf("S1 应禁插对话但允许改文档：%+v", s[0])
	}
	if s[1].Composer != "on" {
		t.Fatalf("S2 应可插对话：%+v", s[1])
	}
	if s[2].Composer != "off" || s[2].CanEditDoc {
		t.Fatalf("S3 应只读且禁对话：%+v", s[2])
	}
	if s[0].LLM.SystemPrompt == "" || len(s[0].Structure) == 0 {
		t.Fatalf("S1 提示词/结构字段应可见可编辑：%+v", s[0])
	}
}

func TestValidateSessionSchemeRejectsConflicts(t *testing.T) {
	base := DefaultSessionScheme()
	cases := []struct {
		name string
		mut  func([]SessionStageScheme) []SessionStageScheme
		want string
	}{
		{"缺段", func(s []SessionStageScheme) []SessionStageScheme { return s[:2] }, "恰含"},
		{"重复段", func(s []SessionStageScheme) []SessionStageScheme { s[2].ID = "s2"; return s }, "重复"},
		{"S1 开 composer", func(s []SessionStageScheme) []SessionStageScheme { s[0].Composer = "on"; return s }, "禁插对话"},
		{"S3 可编辑", func(s []SessionStageScheme) []SessionStageScheme { s[2].CanEditDoc = true; return s }, "只读"},
		{"S2 关 composer", func(s []SessionStageScheme) []SessionStageScheme { s[1].Composer = "off"; return s }, "必须可插对话"},
		{"非法 tier", func(s []SessionStageScheme) []SessionStageScheme { s[0].LLM.ModelTier = "ultra"; return s }, "modelTier"},
		{"未声明 adapter", func(s []SessionStageScheme) []SessionStageScheme {
			s[1].Adapters = append(s[1].Adapters, "shell")
			return s
		}, "adapter 未声明"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := append([]SessionStageScheme{}, base...)
			if err := ValidateSessionScheme(c.mut(s)); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want error containing %q, got %v", c.want, err)
			}
		})
	}
}

func TestMergeSessionSchemeScopeOverride(t *testing.T) {
	base := DefaultSessionScheme()
	override := []SessionStageScheme{{
		ID: "s2", Label: "业务任务执行", Composer: "on", CanEditDoc: true,
		LLM:       SessionStageLLM{Provider: "openai-2", ModelTier: "high", SystemPrompt: "使用业务术语表", RuleRefs: []string{"business-scope/glossary.md"}},
		Structure: []string{"业务术语", "审批档位"}, Special: "domain 词形", Scope: "business-scope",
	}}
	merged, err := MergeSessionScheme(base, override)
	if err != nil {
		t.Fatalf("scope 覆盖应合法：%v", err)
	}
	if len(merged) != 3 || merged[1].Label != "业务任务执行" || merged[1].LLM.Provider != "openai-2" {
		t.Fatalf("覆盖未生效：%+v", merged[1])
	}
	if merged[0].Label != "背景装配" {
		t.Fatalf("未声明段应继承基线：%+v", merged[0])
	}
	// 新增段=冲突显式拒绝
	if _, err := MergeSessionScheme(base, []SessionStageScheme{{ID: "s4", Label: "新段"}}); err == nil {
		t.Fatal("新增段应显式拒绝")
	}
	// 覆盖后越界（把 S1 composer 打开）=拒绝
	if _, err := MergeSessionScheme(base, []SessionStageScheme{{ID: "s1", Label: "x", Composer: "on"}}); err == nil {
		t.Fatal("覆盖后 S1 composer=on 应拒绝")
	}
	cfg := DefaultSessionConfig()
	cfg.ScopeScheme = map[string][]SessionStageScheme{"business-scope": override}
	eff, err := cfg.SchemeForScope("business-scope")
	if err != nil || eff[1].LLM.Provider != "openai-2" {
		t.Fatalf("SchemeForScope 应返回 scope 覆盖：%v %+v", err, eff)
	}
	global, err := cfg.SchemeForScope("")
	if err != nil || global[1].LLM.Provider != "openai-default" {
		t.Fatalf("空 scope=builtin 基线：%v %+v", err, global)
	}
}

// scheme 持久化：三段参数与 scope 覆盖经 SQLite 落库回读；非法覆盖写=拒绝且不污染现存行。
func TestSessionConfigSchemePersists(t *testing.T) {
	r, _ := newSQLiteRepo(t)
	ctx := context.Background()
	cfg := DefaultSessionConfig()
	cfg.Scheme[1].Label = "任务执行·业务"
	cfg.Scheme[1].LLM.SystemPrompt = "业务 LLM 提示词"
	cfg.ScopeScheme = map[string][]SessionStageScheme{
		"business-scope": {{ID: "s2", Label: "业务任务执行", Composer: "on", CanEditDoc: true,
			LLM: SessionStageLLM{Provider: "openai-2", ModelTier: "high", SystemPrompt: "业务提示词"}}},
	}
	if _, err := r.SetSessionConfig(ctx, cfg); err != nil {
		t.Fatalf("SetSessionConfig: %v", err)
	}
	got, err := r.GetSessionConfig(ctx)
	if err != nil {
		t.Fatalf("GetSessionConfig: %v", err)
	}
	if len(got.Scheme) != 3 || got.Scheme[1].Label != "任务执行·业务" || got.Scheme[1].LLM.SystemPrompt != "业务 LLM 提示词" {
		t.Fatalf("scheme 未持久化：%+v", got.Scheme)
	}
	eff, err := got.SchemeForScope("business-scope")
	if err != nil || eff[1].LLM.Provider != "openai-2" {
		t.Fatalf("scope scheme 未持久化：%v %+v", err, eff)
	}
	// 非法覆盖（S1 composer=on）写=拒绝，且现存行不被污染。
	bad := got
	bad.Scheme = append([]SessionStageScheme{}, got.Scheme...)
	bad.Scheme[0].Composer = "on"
	if _, err := r.SetSessionConfig(ctx, bad); err == nil {
		t.Fatal("非法 scheme 应拒绝")
	}
	again, _ := r.GetSessionConfig(ctx)
	if again.Scheme[0].Composer != "off" {
		t.Fatalf("拒绝写后旧值应保持：%+v", again.Scheme[0])
	}
}
