package setup

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"strings"
	"testing"
)

func TestSetupOnlyBootstrapsBuiltins(t *testing.T) {
	ctx := t.Context()
	s := sampleOnboarding(t.TempDir()).Setup
	repo := s.Objects.(guideApply)
	for i := 0; i < 2; i++ {
		if err := s.bootstrapModels(ctx); err != nil {
			t.Fatal(err)
		}
	}
	rows := repo.rows["ConnectorOps"]
	if len(rows) != 2 || rows[0].Name != "connectops-dsh" || rows[1].Name != "connectops-deepseek" {
		t.Fatal(rows)
	}
	cfg := ProviderCfg{Profile: "magpie", BaseURL: "https://example.invalid/v1", Model: "example"}
	if s.applyProvider(ctx, cfg) == nil {
		t.Fatal("accepted an absent connector")
	}
	repo.rows["ConnectorOps"] = append(rows, &repository.Object{Kind: "ConnectorOps", Scope: "global", Name: "connectops-magpie", Content: []byte("spec: {mode: http, ops: [session-list]}")})
	if err := s.applyProvider(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(repo.rows["Provider"][0].Content), "connector: ConnectorOps/global/connectops-magpie") {
		t.Fatal("lost provider binding")
	}
}
