package repository

import (
	"context"
	"strings"
	"testing"
)

// Deleting any lifecycle input that another object still declares is blocked,
// not only the four kinds guarded before (Provider, Capability, ServiceDesc,
// SystemScheme). A referenced Agent or Workflow is no longer removable.
func TestDeleteGuardCoversLifecycleInputs(t *testing.T) {
	r := newRepo(t)
	ctx := context.Background()
	agent := &Object{Kind: "Agent", Scope: "global", Name: "worker", Content: agentYAML("worker", "")}
	flow := &Object{Kind: "Workflow", Scope: "global", Name: "deploy", Content: []byte("apiVersion: core/v1\nkind: Workflow\nmetadata: {scope: global, name: deploy}\nspec:\n  enabled: true\n  phases:\n  - {unit: agent, agentRef: Agent/global/worker}\n")}
	for _, o := range []*Object{agent, flow} {
		if _, _, err := r.Write(ctx, o, "test", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Delete("Agent", "global", "worker", 1, "test", ""); err == nil || !strings.Contains(err.Error(), "仍有引用") {
		t.Fatalf("referenced Agent deleted: %v", err)
	}
	if _, err := r.Delete("Workflow", "global", "deploy", 1, "test", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Delete("Agent", "global", "worker", 1, "test", ""); err != nil {
		t.Fatal(err)
	}
}
