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
		return []*repository.Object{
			{Kind: kind, Name: "team", Content: []byte("metadata: {scope: team}\nspec: {}")},
			{Kind: kind, Name: "shop", Content: []byte("metadata: {scope: shop}\nspec: {parent: team}")},
		}, nil
	}
	return []*repository.Object{{Kind: "Workflow", Scope: "shop", Name: "old", ResourceVersion: 3}}, nil
}
func TestWorkflowCatalogKeepsScopeAndVersion(t *testing.T) {
	binding := map[string]any{"sourceRef": "Workflow/shop/old", "sourceRevision": 3, "system": "team", "family": "simple-task"}
	rule := map[string]any{"type": "rule", "oneShotRef": "Workflow/global/simple-task", "legacyBindings": []any{binding}}
	c := catalogSource{policyObjects{"RuleScheme/global/workflow_run_policy": rule}}
	read := func() WorkflowCatalog { return ReadWorkflowCatalog(t.Context(), c) }
	if got := read()["Workflow/shop/old"].Key(); got != "team/simple-task" {
		t.Fatal(got)
	}
	binding["sourceRevision"] = 4
	if len(read()) != 0 {
		t.Fatal("stale binding")
	}
	binding["sourceRevision"] = 3
	binding["system"] = "other"
	if len(read()) != 0 {
		t.Fatal("foreign group")
	}
	binding["system"] = "team"
	rule["legacyBindings"] = []any{binding, binding}
	if len(read()) != 0 {
		t.Fatal("duplicate alias")
	}
}

func TestWorkflowOwnerIsInstancePolicy(t *testing.T) {
	const slot = lifecycle.WorkflowRunPolicyRef
	c := catalogSource{policyObjects{}}
	system := []byte("metadata: {scope: shop}")
	for _, rule := range []map[string]any{nil, {"oneShotRef": "Workflow/global/simple-task"}, {"sharedWorkflowsOnly": false}} {
		if rule != nil {
			c.policyObjects[slot] = rule
		}
		if err := lifecycle.CheckWorkflowOwner(t.Context(), c, system); err != nil {
			t.Fatal(rule, err)
		}
	}
	c.policyObjects[slot] = map[string]any{"sharedWorkflowsOnly": true}
	for scope, permit := range map[string]bool{"global": true, "team": true, "shop": false, "unknown": false} {
		err := lifecycle.CheckWorkflowOwner(t.Context(), c, []byte("metadata: {scope: "+scope+"}"))
		if permit != (err == nil) {
			t.Fatalf("scope %q: %v", scope, err)
		}
	}
}

func TestWorkflowDesignSectionsAreSeparateFromRunFamilies(t *testing.T) {
	b := map[string]any{"sourceRef": "Workflow/shop/old", "sourceRevision": 3, "system": "team", "family": "simple-task", "designKey": "build"}
	section := map[string]any{"key": "build", "scope": "system", "title": "开发"}
	rule := map[string]any{"designSections": []any{section, map[string]any{"key": "update", "scope": "global", "title": "更新"}}, "legacyBindings": []any{b}}
	c := catalogSource{policyObjects{lifecycle.WorkflowRunPolicyRef: rule}}
	d := ReadWorkflowDirectory(t.Context(), c)
	e := d.Entries["Workflow/shop/old"]
	if len(d.Sections) != 2 || d.Sections[0].System != "team" || d.Sections[1].System != "" || e.KeyForDesign() != "team/build" || e.Key() != "team/simple-task" {
		t.Fatalf("%+v", d)
	}
	b["sourceRevision"] = 4
	if got := ReadWorkflowDirectory(t.Context(), c); len(got.Sections) != 2 || len(got.Entries) != 0 {
		t.Fatal(got)
	}
	b["sourceRevision"] = 3
	b["designKey"] = "update"
	if len(ReadWorkflowDirectory(t.Context(), c).Sections) != 0 {
		t.Fatal("cross-scope section")
	}
	delete(b, "designKey")
	rule["designSections"] = []any{section, section}
	if len(ReadWorkflowDirectory(t.Context(), c).Sections) != 0 {
		t.Fatal("duplicate")
	}
}
