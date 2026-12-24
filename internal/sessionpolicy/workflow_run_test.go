package sessionpolicy

import (
	"context"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type workflowGroupObjects struct{ policyObjects }

func (workflowGroupObjects) List(_ context.Context, kind, scope string) ([]*repository.Object, error) {
	return []*repository.Object{{Kind: "ServiceDesc", Name: "shop", Content: []byte("spec: {serviceGroup: storefront}")}}, nil
}

func TestOneShotGroupPolicyDoesNotFallThrough(t *testing.T) {
	const slot = "RuleScheme/storefront/workflow_run_policy"
	const local = "Workflow/storefront/shared"
	f := policyObjects{"Workflow/global/simple-shot": {"enabled": true}, local: {"enabled": true}}
	resolve := func() (OneShotRoute, error) { return ResolveOneShot(t.Context(), workflowGroupObjects{f}, "shop") }
	if route, err := resolve(); err != nil || route.WorkflowRef != "Workflow/global/simple-shot" {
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
