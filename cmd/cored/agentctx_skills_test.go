package main

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/skill"
)

// #261：global skill 注入段只含启用技能——disable 后下一次 ContextPack 立刻不可见。
func TestAgentCtxSkillsInjection(t *testing.T) {
	store := skill.NewFileStore(t.TempDir())
	if _, err := store.Save(skill.Entry{Name: "patrol-drift", Description: "每日巡检漂移", Body: "1. 读运行记录\n2. 出建议"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Save(skill.Entry{Name: "off-skill", Body: "1. 不该注入"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled("off-skill", false); err != nil {
		t.Fatal(err)
	}
	ix := contextidx.New(nil, func() []string { return nil })
	a := newAgentCtxAssembler(ix, nil, nil)
	a.skills = func() []skill.Entry {
		rows, err := store.List()
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	pack := a.Pack("Repository/global/core_system_workservice#261", "global skill 面")
	if pack == nil {
		t.Fatal("Pack 非 nil（空索引=Degraded 装配，不应整包缺席）")
	}
	prompt, _ := pack["prompt"].(string)
	if !strings.Contains(prompt, "【global skills（已启用）】") || !strings.Contains(prompt, "patrol-drift") {
		t.Fatalf("启用技能未进注入段:\n%s", prompt)
	}
	if strings.Contains(prompt, "off-skill") {
		t.Fatalf("停用技能仍被注入:\n%s", prompt)
	}
	names, _ := pack["skills"].([]string)
	if len(names) != 1 || names[0] != "patrol-drift" {
		t.Fatalf("payload skills 投影=%v", pack["skills"])
	}
}

func TestSkillsPromptSectionSkipsBrokenAndTruncates(t *testing.T) {
	rows := []skill.Entry{
		{Name: "ok", Body: strings.Repeat("字", 30), Enabled: true},
		{Name: "broken", Enabled: true, ParseError: "bad"},
		{Name: "off", Enabled: false},
	}
	sec := skillsPromptSection(rows, 10)
	if !strings.Contains(sec, "- ok") || strings.Contains(sec, "broken") || strings.Contains(sec, "off") {
		t.Fatalf("注入段过滤不符:\n%s", sec)
	}
	if !strings.Contains(sec, "截断") {
		t.Fatalf("超长正文未截断:\n%s", sec)
	}
}
