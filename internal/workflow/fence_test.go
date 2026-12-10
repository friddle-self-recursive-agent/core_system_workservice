package workflow

import "testing"

// fence_test.go —— #458 围栏收敛面单点纯映射测试（workflow.md 规则 24 机读词形）。

func TestFenceDomainForms(t *testing.T) {
	cases := []struct{ scope, want string }{
		{"", "global"},                          // 空=无围栏面（手动 run/程序化通路）
		{"builtin", "global"},                   // builtin=起源标记不作寻址键（scope.md §1 注）
		{"global", "global"},                    // Global 层=全局面（上限缺席）
		{"devops", "systems/devops"},            // System 层
		{"core_system/default", "systems/core_system/instances/default"}, // Instance 层
		{"systems/devops", "systems/devops"},    // 已是路径形原样
	}
	for _, c := range cases {
		if got := FenceDomain(c.scope); got != c.want {
			t.Fatalf("FenceDomain(%q)=%q 期望 %q", c.scope, got, c.want)
		}
	}
}

func TestFenceNoteNamesWorkflowAndScope(t *testing.T) {
	note := FenceNote("core-system-developer-loop", "devops")
	if note == "" || !containsFence(note, "core-system-developer-loop") || !containsFence(note, "devops") {
		t.Fatalf("FenceNote 未携 workflow/scope 词形: %q", note)
	}
	if !containsFence(note, "#458") {
		t.Fatalf("FenceNote 未锚规则出处: %q", note)
	}
}

func TestWFEdgesFencedWordForm(t *testing.T) {
	if WFEdgesFenced() != "WFEdgesFenced" || EdgeFenced != "wf-fenced" {
		t.Fatalf("围栏注记词形漂移: event=%s row=%s", WFEdgesFenced(), EdgeFenced)
	}
}

func containsFence(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestFenceNoteNamesWorkflowAndScope2(t *testing.T) {
	note := FenceNote("core-system-developer-loop", "devops")
	if !containsFence(note, "core-system-developer-loop") || !containsFence(note, "devops") || !containsFence(note, "#458") {
		t.Fatalf("FenceNote 词形缺锚: %q", note)
	}
}
