package apiserver

import (
	"reflect"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
)

func TestGeneratedUserDocuments(t *testing.T) {
	const stamp = "2026-01-01T00:00:00Z"
	b := usersys.Binding{Name: "test", User: "user/a", Kind: "ldap", Ref: "a: b\n# literal", Active: false, BoundAt: stamp}
	raw, err := bindingYAML(b.Name, b)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := parseBindingDoc(raw); err != nil || got != b {
		t.Fatalf("binding: %+v %v", got, err)
	}
	if got, err := parseBindingDoc([]byte("spec: {user: a}")); err != nil || !got.Active {
		t.Fatalf("legacy binding without active: %+v %v", got, err)
	}
	for _, quiet := range []string{"", "21:30"} {
		p := usersys.Prefs{User: "user/a", Name: prefsObjName("user/a"), Channels: []usersys.PrefsChannelRow{{Kind: "im", Route: "team: notifications"}}, MinLevel: "warn", QuietFrom: quiet, QuietTo: quiet, UpdatedAt: stamp}
		raw, err = prefsYAML(p)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := parsePrefsDoc(raw); err != nil || !reflect.DeepEqual(p, got) {
			t.Fatalf("prefs: %+v %v", got, err)
		}
	}
}
