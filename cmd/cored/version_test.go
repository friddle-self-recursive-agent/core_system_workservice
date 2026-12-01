package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestWriteVersionSubcommand(t *testing.T) {
	cases := []struct {
		name string
		args []string
		hit  bool
	}{
		{"no args", nil, false},
		{"other flag", []string{"--scheme", "x"}, false},
		{"version", []string{"version"}, true},
		{"version with trailing arg", []string{"version", "extra"}, true},
		{"version not first", []string{"--scheme", "version"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if got := writeVersion(&buf, tc.args); got != tc.hit {
				t.Fatalf("writeVersion(%v) hit=%v, want %v", tc.args, got, tc.hit)
			}
			if !tc.hit {
				if buf.Len() != 0 {
					t.Fatalf("non-version args wrote %q, want empty", buf.String())
				}
				return
			}
			line := buf.String()
			if !strings.HasPrefix(line, "cored commit="+buildCommit+" built=") {
				t.Fatalf("version line %q missing commit=%s", line, buildCommit)
			}
			if parseBuildCommit(line) != buildCommit {
				t.Fatalf("parseBuildCommit(%q) != buildCommit %q", line, buildCommit)
			}
		})
	}
}

func TestParseBuildCommit(t *testing.T) {
	cases := []struct {
		line string
		want string
	}{
		{"cored commit=abc123 built=2026-11-28T00:00:00Z", "abc123"},
		{"cored commit=unknown built=unknown", "unknown"},
		{"cored commit= built=x", "unknown"},
		{"CORED_READY addr=127.0.0.1:1 commit=late built=x", "late"},
		{"", "unknown"},
		{"garbage", "unknown"},
	}
	for _, tc := range cases {
		if got := parseBuildCommit(tc.line); got != tc.want {
			t.Errorf("parseBuildCommit(%q)=%q, want %q", tc.line, got, tc.want)
		}
	}
}

func TestWriteVersionInjectedVersion(t *testing.T) {
	oldV, oldC, oldT := buildVersion, buildCommit, buildTime
	defer func() { buildVersion, buildCommit, buildTime = oldV, oldC, oldT }()
	buildVersion, buildCommit, buildTime = "v0.1.0", "abc1234", "2026-12-01T00:00:00Z"

	var buf bytes.Buffer
	if !writeVersion(&buf, []string{"version"}) {
		t.Fatal("version 子命令未命中")
	}
	line := buf.String()
	if !strings.HasPrefix(line, "cored version=v0.1.0 commit=abc1234 built=2026-12-01T00:00:00Z") {
		t.Fatalf("注入版本未回读：%q", line)
	}
	// watchdog 仍按 commit= 判据对齐；version= 前缀不得破坏解析。
	if got := parseBuildCommit(line); got != "abc1234" {
		t.Fatalf("parseBuildCommit(%q)=%q, want abc1234", line, got)
	}

	// 未注入/unknown=诚实省略 version= 字段，不伪造版本号。
	for _, v := range []string{"", "unknown", "UNKNOWN"} {
		buildVersion = v
		buf.Reset()
		if !writeVersion(&buf, []string{"version"}) {
			t.Fatalf("buildVersion=%q 时 version 子命令未命中", v)
		}
		if strings.Contains(buf.String(), "version=") {
			t.Fatalf("buildVersion=%q 时不应回读 version=：%q", v, buf.String())
		}
	}
}
