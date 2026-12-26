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
