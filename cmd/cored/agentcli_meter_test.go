package main

import (
	"context"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"os/exec"
	"testing"
)

func TestAgentCLIOriginCheckout(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CORE_DEV_ROOT", root)
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("%v %s", e, b)
		}
	}
	git("init", "repo")
	git("-C", "repo", "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "test")
	node := workflow.NodeView{}
	check := func(want string) {
		t.Helper()
		got, ok := nodeCheckoutBase(context.Background(), node, "repo")
		if got != want || ok != (want != "") {
			t.Fatalf("got %q,%t want %q", got, ok, want)
		}
	}
	check("")
	git("-C", "repo", "update-ref", "refs/remotes/origin/trunk", "HEAD")
	check("trunk")
	git("-C", "repo", "update-ref", "refs/remotes/origin/release/a", "HEAD")
	check("")
	git("-C", "repo", "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/release/a")
	check("release/a")
	node.Params = map[string]any{"checkoutBase": " main "}
	check("main")
}
func TestAgentCLIReceiptUsage(t *testing.T) {
	s := workflow.LLMSnapshot{Model: "actual"}
	for _, raw := range []string{`{}`, `{"usage":{"input_tokens":1,"cached_input_tokens":2}}`, `{"usage":{"input_tokens":1,"output_tokens":-1}}`, `{"usage":{"input_tokens":10,"total_tokens":12}}`} {
		attachConnectorUsage(&s, []byte(raw))
		if s.Usage != nil {
			t.Fatal(raw)
		}
	}
	attachConnectorUsage(&s, []byte(`{"usage":{"input_tokens":10,"cached_input_tokens":8,"output_tokens":4}}`))
	if s.Usage == nil || s.Usage.TotalTokens != 14 || s.Usage.CacheReadTokens != 8 || s.Usage.Model != "actual" {
		t.Fatal(s.Usage)
	}
}
