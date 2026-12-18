package main

import (
	"strings"
	"testing"
)

func TestQuestionDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	const dsn = "mariadb:alice:fixture@tcp(db:3306)/docs"
	path, err := questionDirectory("", dsn)
	if err != nil || !strings.HasPrefix(path, home+"/.dsh/") || strings.Contains(path, "fixture") || !strings.HasSuffix(path, "/agent-questions") {
		t.Fatal("bad DSN fallback", err)
	}
	for _, tc := range []struct{ hint, ops, want string }{
		{" /persistent/asks ", dsn, "/persistent/asks"},
		{"", "/srv/data/ops.db", "/srv/data/agent-questions"},
		{"", "", ""},
	} {
		got, err := questionDirectory(tc.hint, tc.ops)
		if err != nil || got != tc.want {
			t.Errorf("want %q, got %q (%v)", tc.want, got, err)
		}
	}
}
