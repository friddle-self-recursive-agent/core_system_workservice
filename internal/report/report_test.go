package report

import (
	"testing"
)

func TestBodyParseRoundTrip(t *testing.T) {
	obj := Body("global", "bug-abc", Spec{Type: TypeBug, System: "app", Summary: "重复入账", Outcome: "open"})
	spec, ok := Parse(obj.Content)
	if !ok || spec.Type != TypeBug || spec.System != "app" || spec.Summary != "重复入账" {
		t.Fatalf("parse: %v\n%s", ok, obj.Content)
	}
	diff := DiffInput{Repo: "team", Path: "systems/app/docs/a.md", Action: "update", ToSha: "abc", Old: []byte("a\nb\n"), New: []byte("a\nc\n")}
	obj2 := Body("global", NameForDiff("DesignDoc/team/systems/app/docs/a.md", "abc"), Spec{Type: TypeDiff, Target: "DesignDoc/team/systems/app/docs/a.md", Revision: "abc", Summary: "update"})
	_ = diff
	if s, ok := Parse(obj2.Content); !ok || s.Type != TypeDiff || s.Revision != "abc" {
		t.Fatalf("diff parse: %v %s", ok, obj2.Content)
	}
}

func TestAliasGenerationAndPersistence(t *testing.T) {
	cases := []struct {
		spec Spec
		want string
	}{
		{Spec{Type: TypeStage, System: "commerce", Stage: "development", Run: 2205, Action: "stage:Succeeded", Outcome: "Succeeded", Summary: "成功"},
			"阶段报告 · 开发 · commerce · #2205 · 已完成"},
		{Spec{Type: TypeAcceptance, System: "commerce", Run: 2212, Outcome: "passed", Summary: "验收通过"},
			"验收报告 · commerce · #2212 · 通过"},
		{Spec{Type: TypeState, System: "commerce", Outcome: "insync", Summary: "同步"},
			"状态报告 · commerce · 已同步"},
		{Spec{Type: TypeDiff, Target: "DesignDoc/team/systems/team/docs/design.md",
			Diff: map[string]any{"path": "systems/team/docs/design.md", "added": 12, "removed": 3}, Summary: "diff"},
			"文档差异 · design.md · +12/-3"},
	}
	for _, tc := range cases {
		if got := AliasOf(tc.spec); got != tc.want {
			t.Errorf("AliasOf(%+v)=%q want %q", tc.spec, got, tc.want)
		}
		obj := Body("global", "report-test", tc.spec)
		parsed, ok := Parse(obj.Content)
		if !ok || parsed.Alias != tc.want {
			t.Fatalf("stored alias missing: ok=%v alias=%q\n%s", ok, parsed.Alias, obj.Content)
		}
	}
	// Explicit aliases win and do not alter the deterministic idempotency name.
	spec := Spec{Type: TypeAcceptance, System: "commerce", Run: 7, Outcome: "passed", Summary: "ok", Alias: "自定义别名"}
	if AliasOf(spec) != "自定义别名" {
		t.Fatalf("explicit alias lost: %q", AliasOf(spec))
	}
	base := spec
	base.Alias = ""
	if NameOf(spec) != NameOf(base) {
		t.Fatalf("alias must not change report identity")
	}
	// Old reports without alias are still readable through the fallback.
	old := []byte("apiVersion: core/v1\nkind: Report\nmetadata: {scope: global, name: old}\nspec: {type: StageReport, system: commerce, stage: bootstrap, run: 12, action: 'stage:Succeeded', outcome: Succeeded, summary: done}\n")
	if parsed, ok := Parse(old); !ok || parsed.Alias != "阶段报告 · 初始化 · commerce · #12 · 已完成" {
		t.Fatalf("old report alias fallback=%q ok=%v", parsed.Alias, ok)
	}
}
