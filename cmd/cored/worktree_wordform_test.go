// worktree_wordform_test.go —— #291 根因④回归：worktree/branch 词形单点。整型键保持既有
// issue-<N> 词形（存量簇/回评/审计零翻转）；ref:* 伪键改 ref-<消毒键>（不再生成宿主 job
// 不可能落地的整型指令）；冒号/斜杠消毒为连字符（目录名安全）。
package main

import (
	"strings"
	"testing"
)

func TestWorktreeWordForm291(t *testing.T) {
	cases := []struct{ key, want string }{
		{"291", "worktrees/issue-291"},             // 整型=既有词形零翻转
		{" 42 ", "worktrees/issue-42"},             // 空白修剪
		{"ref:core:291", "worktrees/ref-core-291"}, // ref:* 伪键=消毒词形
		{"cluster:ui:k1", "worktrees/ref-cluster-ui-k1"},
	}
	for _, c := range cases {
		if got := worktreeWordForm(c.key); got != c.want {
			t.Fatalf("worktreeWordForm(%q)=%q 期望 %q", c.key, got, c.want)
		}
	}
	if got := worktreeWordForm(""); got != "" {
		t.Fatalf("空键=诚实缺席: %q", got)
	}
}

func TestBranchWordForm291(t *testing.T) {
	if got := branchWordForm("291"); got != "agent/issue-291" {
		t.Fatalf("整型 branch 词形漂移: %q", got)
	}
	if got := branchWordForm("ref:core:291"); got != "agent/ref-core-291" {
		t.Fatalf("ref 键 branch 词形错误: %q", got)
	}
}

func TestClusterDirective291BothWordForms(t *testing.T) {
	d := clusterDirective(3)
	for _, word := range []string{"worktrees/issue-", "worktrees/ref-", "agent/issue-", "agent/ref-"} {
		if !strings.Contains(d, word) {
			t.Fatalf("clusterDirective 缺 %q 词形说明: %s", word, d)
		}
	}
}
