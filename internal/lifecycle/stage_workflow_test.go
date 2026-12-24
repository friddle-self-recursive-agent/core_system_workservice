package lifecycle

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"testing"
)

func TestSharedStagesKeepSeparateReviewedInputs(t *testing.T) {
	ctx, repo, read := fixture(t)
	const ref = "Workflow/team/ship"
	const scheme = "SystemScheme/app/default"
	stages, flows, inputs := Map{}, Map{}, Map{}
	for _, stage := range []string{"development", "deployment", "verification"} {
		flows[stage] = ref
		inputs[stage] = Map{"agents": Map{"task": Map{"agentRef": "Agent/global/helper", "agentWorkRef": "WorkScheme/app/" + stage}}}
		stages[stage] = Map{"stage": stage, "nodes": []string{"start", "task"}, "transitions": []Map{{"from": "Idle", "on": "advance", "to": "Executing"}}}
	}
	flow := Body("Workflow", "team", "ship", Map{"enabled": true, "phases": []Map{{"name": "start", "phase": "Idle", "unit": "gate"}, {"name": "task", "phase": "Executing", "unit": "agent"}}, "planStages": stages}, nil, 0)
	cfg := Body("SystemScheme", "app", "default", Map{"workflows": flows, "workflowInputs": inputs}, nil, 0)
	put(t, ctx, repo, Body("ServiceDesc", "app", "app", Map{"schemeRef": "default", "initialState": "design", "serviceGroup": "team"}, nil, 0), cfg, flow)
	g := read()
	g.DeliveryBindings = func(obj *Object, system string) (delivery.Bindings, error) {
		if system != "app" || ID(obj) != ref {
			t.Fatal("incorrect execution identity")
		}
		var spec Map
		if err := repository.DecodeObjectSpec(obj.Content, &spec); err != nil {
			t.Fatal(err)
		}
		return delivery.Bindings{WorkflowDigest: text(mapping(asList(spec["phases"])[1])["agentWorkRef"])}, nil
	}
	p, err := g.Plan(ctx, Request{System: "app", Operation: "state", State: "syncing"}, nil)
	if err != nil || len(p.Blockers) > 0 || p.Delivery == nil || len(p.Delivery.Bindings) != 3 {
		t.Fatalf("preview %v %v", err, p.Blockers)
	}
	frozen, err := ReadPlan(p.Record("app", 0))
	if err != nil {
		t.Fatal(err)
	}
	for stage := range stages {
		b, ok := frozen.Delivery.Binding(ref, stage)
		if !ok || b.WorkflowDigest != "WorkScheme/app/"+stage || b.StageScheme != scheme {
			t.Fatal("stage binding", stage, b)
		}
		if _, err = ReviewedStage(ctx, repo, "team", "ship", "app", stage, scheme, b.Versions); err != nil {
			t.Fatal(err)
		}
		if _, err = ReviewedStage(ctx, repo, "other", "ship", "app", stage, scheme, b.Versions); err == nil {
			t.Fatal("other group accepted")
		}
		b.Versions[scheme]++
		if _, err = ReviewedStage(ctx, repo, "team", "ship", "app", stage, scheme, b.Versions); err == nil {
			t.Fatal("changed version accepted")
		}
	}
	inputs["development"] = Map{"agents": Map{"task": Map{"agentRef": "Agent/global/helper", "agentWorkRef": "WorkScheme/other/development"}}}
	bad := Body("SystemScheme", "app", "default", Map{"workflows": flows, "workflowInputs": inputs}, nil, 0)
	if _, err = ExpandStageWorkflow(flow, bad, "app", "development"); err == nil {
		t.Fatal("cross-system work accepted")
	}
}
