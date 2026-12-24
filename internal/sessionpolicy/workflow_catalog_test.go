package sessionpolicy

import (
	"context"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type catalogSource struct{ policyObjects }

func (c catalogSource) List(_ context.Context, kind, scope string) ([]*repository.Object, error) {
	if kind == "ServiceDesc" {
		return []*repository.Object{{Kind: kind, Name: "shop", Content: []byte("spec: {serviceGroup: team}")}}, nil
	}
	return []*repository.Object{{Kind: "Workflow", Scope: "shop", Name: "old", ResourceVersion: 3}}, nil
}
func TestWorkflowCatalogKeepsScopeAndVersion(t *testing.T) {
	binding := map[string]any{"sourceRef": "Workflow/shop/old", "sourceRevision": 3, "systemGroup": "team", "family": "simple-shot"}
	rule := map[string]any{"type": "rule", "oneShotRef": "Workflow/global/simple-shot", "legacyBindings": []any{binding}}
	c := catalogSource{policyObjects{"RuleScheme/global/workflow_run_policy": rule}}
	read := func() WorkflowCatalog { return ReadWorkflowCatalog(t.Context(), c) }
	if got := read()["Workflow/shop/old"].Key(); got != "team/simple-shot" {
		t.Fatal(got)
	}
	binding["sourceRevision"] = 4
	if len(read()) != 0 {
		t.Fatal("stale binding")
	}
	binding["sourceRevision"] = 3
	binding["systemGroup"] = "other"
	if len(read()) != 0 {
		t.Fatal("foreign group")
	}
	binding["systemGroup"] = "team"
	rule["legacyBindings"] = []any{binding, binding}
	if len(read()) != 0 {
		t.Fatal("duplicate alias")
	}
	for scope, permit := range map[string]bool{"global": true, "team": true, "shop": false, "unknown": false} {
		err := lifecycle.CheckWorkflowOwner(t.Context(), c, []byte("metadata: {scope: "+scope+"}"))
		if permit != (err == nil) {
			t.Fatalf("scope %q: %v", scope, err)
		}
	}
}
