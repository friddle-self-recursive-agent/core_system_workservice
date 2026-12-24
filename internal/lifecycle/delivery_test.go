package lifecycle

import (
	"slices"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
)

func TestDeliveryPlanPinsUnitsAndEvidence(t *testing.T) {
	ctx, r, read := fixture(t)
	const wf = "Workflow/global/build"
	cfg := delivery.Config{Units: []delivery.Unit{
		{Name: "identity", Repo: "app/services", WritePaths: []string{"account/"}, AcceptanceRefs: []string{"login"}},
		{Name: "backend", Repo: "app/services", WritePaths: []string{"backend/"}, AcceptanceRefs: []string{"orders"}},
	}, Acceptance: map[string]delivery.Criterion{"login": {Owner: "identity", Level: "contract", Evidence: []string{"auth"}}, "orders": {Owner: "backend", Level: "unit", Evidence: []string{"order"}}}}
	put(t, ctx, r, Body("ServiceDesc", "app", "app", Map{"schemeRef": "default", "initialState": "design"}, nil, 0), Body("Workflow", "global", "build", Map{"enabled": true}, nil, 0), Body("SystemScheme", "app", "default", Map{"workflows": Map{"development": wf, "deployment": wf, "verification": wf}, "delivery": cfg}, nil, 0))
	g := read()
	digest := "doc-v1"
	g.DeliveryBindings = func(o *Object, _ string) (delivery.Bindings, error) {
		return delivery.Bindings{Documents: map[string]string{"design": digest}, Versions: map[string]int64{ID(o): o.ResourceVersion}, Operations: []string{"tests#run"}}, nil
	}
	q := Request{System: "app", Operation: "state", State: "syncing"}
	p, err := g.Plan(ctx, q, nil)
	if err != nil || len(p.Blockers) != 0 || len(p.Stages) != 7 || p.Stages[4].Unit != "backend" {
		t.Fatalf("%+v %v", p, err)
	}
	a := p.Assignment(2)
	if a.Stage != "deployment" || a.Unit.Name != "identity" || len(a.Acceptance) != 1 || a.Bindings.Documents["design"] != "doc-v1" {
		t.Fatal(a)
	}
	record, err := ReadPlan(p.Record("app", 0))
	if err != nil || Hash(record.Delivery) != Hash(p.Delivery) || record.Assignment(6).Unit.Name != "backend" {
		t.Fatal(record, err)
	}
	digest = "doc-v2"
	next, err := g.Plan(ctx, q, nil)
	if err != nil || next.Digest == p.Digest || next.Delivery.Digest == p.Delivery.Digest || record.Assignment(2).Bindings.Documents["design"] != "doc-v1" {
		t.Fatal("reviewed snapshot changed")
	}
	sys, _ := g.System("app")
	if diff := g.DeliveryChanges(record, sys); !slices.ContainsFunc(diff, func(s string) bool { return strings.Contains(s, "doc-v1") && strings.Contains(s, "doc-v2") }) {
		t.Fatal(diff)
	}
}

func TestSystemPlanPinsInputsWithoutDeliveryUnits(t *testing.T) {
	ctx, r, read := fixture(t)
	const wf = "Workflow/global/task"
	put(t, ctx, r, Body("ServiceDesc", "app", "app", Map{"initialState": "design"}, nil, 0),
		Body("Workflow", "global", "task", Map{"enabled": true}, nil, 0),
		Body("SystemScheme", "app", "custom", Map{"workflows": Map{"development": wf, "deployment": wf, "verification": wf}}, nil, 0))
	g := read()
	g.DeliveryBindings = func(obj *Object, _ string) (delivery.Bindings, error) {
		return delivery.Bindings{WorkflowDigest: "reviewed"}, nil
	}
	p, err := g.Plan(ctx, Request{System: "app", Operation: "state", State: "syncing"}, nil)
	if err != nil || len(p.Blockers) != 0 || len(p.Stages) != 4 || p.Delivery == nil || p.Delivery.Bindings[wf].WorkflowDigest != "reviewed" || p.Delivery.SchemeVersions["SystemScheme/app/custom"] == 0 || p.Assignment(1) != nil {
		t.Fatal(p, err)
	}
	sys, _ := g.System("app")
	record, err := ReadPlan(p.Record("app", 0))
	if err != nil {
		t.Fatal(err)
	}
	if diff := g.DeliveryChanges(record, sys); len(diff) != 0 {
		t.Fatalf("persisting a plan without units must not queue a revision: %v", diff)
	}
	record.Delivery.Acceptance = map[string]delivery.Criterion{"removed": {Owner: "unit"}}
	if diff := g.DeliveryChanges(record, sys); len(diff) != 1 || !strings.Contains(diff[0], "removed") {
		t.Fatalf("real acceptance removal was missed: %v", diff)
	}
}
