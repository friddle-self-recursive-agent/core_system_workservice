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
