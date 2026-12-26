package docrepo

import (
	"strings"
	"testing"
)

func TestSelfStatusWarning(t *testing.T) {
	clean := "---\nstatus: draft\n---\n# Guide\n\n正文说明。\n"
	if got := SelfStatusWarning([]byte(clean)); got != "" {
		t.Fatalf("frontmatter status should not warn: %q", got)
	}
	if got := SelfStatusWarning([]byte("# Guide\n\n状态：待评审草稿\n")); !strings.Contains(got, "状态自述") || !strings.Contains(got, "第 3 行") {
		t.Fatalf("expected warning, got %q", got)
	}
	if got := SelfStatusWarning([]byte("本文档为草稿，待评审。\n")); got == "" {
		t.Fatal("missing warning for self description")
	}
}
