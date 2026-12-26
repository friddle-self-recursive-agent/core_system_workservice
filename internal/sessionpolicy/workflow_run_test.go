package sessionpolicy

import (
	"context"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type workflowGroupObjects struct{ policyObjects }

func (workflowGroupObjects) List(_ context.Context, kind, scope string) ([]*repository.Object, error) {
	return []*repository.Object{
		{Kind: "ServiceDesc", Name: "storefront", Content: []byte("metadata: {scope: storefront}\nspec: {}")},
		{Kind: "ServiceDesc", Name: "shop", Content: []byte("metadata: {scope: shop}\nspec: {parent: storefront}")},
	}, nil
}

func TestOneShotGroupPolicyDoesNotFallThrough(t *testing.T) {
	const slot = "RuleScheme/storefront/workflow_run_policy"
	const local = "Workflow/storefront/shared"
	f := policyObjects{"Workflow/global/simple-task": {"enabled": true}, local: {"enabled": true}}
	resolve := func() (OneShotRoute, error) { return ResolveOneShot(t.Context(), workflowGroupObjects{f}, "shop") }
	if route, err := resolve(); err != nil || route.WorkflowRef != "Workflow/global/simple-task" {
		t.Fatal(route, err)
	}
	f[slot] = map[string]any{"oneShotRef": local}
	if route, err := resolve(); err != nil || route.WorkflowRef != local || route.PolicyRef != slot || route.PolicyRevision != 4 || route.WorkflowRevision != 4 {
		t.Fatal(route, err)
	}
	for _, bad := range []string{"", "Workflow/other/shared", "Agent/shop/shared", "Workflow/storefront/missing", "Workflow/storefront/shared@1"} {
		f[slot]["oneShotRef"] = bad
		if route, err := resolve(); err == nil {
			t.Fatalf("invalid override %q routed to %+v", bad, route)
		}
	}
	f[slot]["oneShotRef"] = local
	f[slot]["enabled"] = false
	if _, err := resolve(); err == nil {
		t.Fatal("ignored disabled project rule")
	}
	f[slot]["enabled"] = true
	f[local]["enabled"] = false
	if _, err := resolve(); err == nil {
		t.Fatal("ignored disabled workflow")
	}
}

func TestOneShotSystemPolicyPrecedenceAndInstanceRestriction(t *testing.T) {
	const global = "RuleScheme/global/workflow_run_policy"
	const slot = "RuleScheme/shop/workflow_run_policy"
	const team = "RuleScheme/storefront/workflow_run_policy"
	const ref = "Workflow/shop/own"
	const shared = "Workflow/storefront/shared"
	f := policyObjects{ref: {"enabled": true}, shared: {"enabled": true}, slot: {"oneShotRef": ref}, team: {"oneShotRef": shared}}
	src := workflowGroupObjects{f}
	check := func(want, policy string) {
		t.Helper()
		r, err := ResolveOneShot(t.Context(), src, "shop")
		if r.WorkflowRef != want || r.PolicyRef != policy || err != nil {
			t.Fatal(r, err)
		}
	}
	check(ref, slot)
	validate := Validator(src, "RuleScheme")
	own := "apiVersion: core/v1\nkind: RuleScheme\nmetadata: {scope: shop, name: workflow_run_policy}\nspec:\n  oneShotRef: "
	for _, target := range []string{ref, shared, "Workflow/global/simple-task"} {
		if err := validate([]byte(own + target)); err != nil {
			t.Fatal(target, err)
		}
	}
	for _, target := range []string{"Workflow/alien/test", ref + "\n  sharedWorkflowsOnly: false"} {
		if err := validate([]byte(own + target)); err == nil {
			t.Fatal(target)
		}
	}
	f[slot]["oneShotRef"] = shared
	check(shared, slot)
	f[slot]["enabled"] = false
	if _, err := ResolveOneShot(t.Context(), src, "shop"); err == nil {
		t.Fatal("ignored disabled system policy")
	}
	f[global] = map[string]any{"sharedWorkflowsOnly": true, "oneShotRef": "Workflow/global/simple-task"}
	if err := validate([]byte(own + ref)); err == nil {
		t.Fatal("system policy accepted under shared-only restriction")
	}
	check(shared, team)
	f[global]["sharedWorkflowsOnly"] = false
	f[slot] = map[string]any{"oneShotRef": ref}
	check(ref, slot)
	delete(f, slot)
	delete(f, team)
	f[global]["oneShotRef"] = shared
	if _, err := ResolveOneShot(t.Context(), src, "shop"); err == nil {
		t.Fatal("global policy points to a group")
	}
}
