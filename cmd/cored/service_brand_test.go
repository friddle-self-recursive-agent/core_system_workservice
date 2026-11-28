package main

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/brand"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// TestBriefingBrandIdentity #60 service-session briefing 首行带品牌自我认知：
// 业务实体（planItem/judge/issue）可缺席，identity 恒在场（问身份答 Fio+全称）。
func TestBriefingBrandIdentity(t *testing.T) {
	b := &serviceSpawnBridge{}
	brief := b.briefing(workflow.RunRecord{})
	if brief == nil {
		t.Fatal("briefing 缺席：品牌 identity 应恒在场")
	}
	got, ok := brief["identity"].(string)
	if !ok || got != brand.Self {
		t.Fatalf("identity 错误: %#v", brief["identity"])
	}
	for _, word := range []string{"Fio", "friddle-self-recursive-agent", "身份"} {
		if !strings.Contains(got, word) {
			t.Fatalf("identity 缺 %q: %q", word, got)
		}
	}
	if len(brief) != 1 {
		t.Fatalf("无业务实体时 briefing 应只带 identity，实际键=%d", len(brief))
	}
}
