package main

// trace_declare_test.go —— #189 空态可派生设计锚投影装配单测（读侧零写路径；据可查红线：
// 不在册名=零投影不编造设计关联）。
import (
	"strings"
	"testing"
)

func TestTraceDeclareSinkBuiltinWorkflow(t *testing.T) {
	s := traceDeclareSink{}
	out := s.DeclaredTraceAnchors("Workflow", "builtin", "gh-issue-trigger")
	if len(out) == 0 || !strings.Contains(out[0], "verifies:") || !strings.Contains(out[0], "concepts/workflow.md@69") {
		t.Fatalf("builtin workflow 锚投影不符: %v", out)
	}
	if !strings.Contains(strings.Join(out, "\n"), "§9c") {
		t.Fatalf("权威章节锚缺席: %v", out)
	}
}

func TestTraceDeclareSinkVerifyDoc(t *testing.T) {
	s := traceDeclareSink{}
	out := s.DeclaredTraceAnchors("Doc", "global", "acceptance-run17")
	if len(out) != 1 || !strings.Contains(out[0], "rule/rule_ux.md") || !strings.Contains(out[0], "R-UX-3") {
		t.Fatalf("验收报告检查单锚投影不符: %v", out)
	}
}

func TestTraceDeclareSinkZeroProjection(t *testing.T) {
	s := traceDeclareSink{}
	if got := s.DeclaredTraceAnchors("Workflow", "global", "no-such-wf"); got != nil {
		t.Fatalf("不在册名须零投影（不编造）: %v", got)
	}
	if got := s.DeclaredTraceAnchors("Doc", "global", "random-doc"); got != nil {
		t.Fatalf("非验收报告 Doc 须零投影: %v", got)
	}
}

func TestTraceDeclaredYAMLWordShape(t *testing.T) {
	y := traceDeclaredYAML("Workflow", "builtin", "agent-release")
	if !strings.Contains(y, "trace:") || !strings.Contains(y, "verifies:") || !strings.Contains(y, "designRev") {
		t.Fatalf("预填词形不符: %q", y)
	}
	if got := traceDeclaredYAML("Workflow", "global", "unknown"); got != "" {
		t.Fatalf("零声明须空串: %q", got)
	}
}
