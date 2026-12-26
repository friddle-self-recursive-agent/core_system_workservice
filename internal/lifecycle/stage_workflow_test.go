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
	put(t, ctx, repo, Body("ServiceDesc", "team", "team", Map{"goalRef": "team/docs/goal.md", "descRef": "team/docs/desc.md"}, nil, 0),
		Body("ServiceDesc", "app", "app", Map{"schemeRef": "default", "initialState": "design", "parent": "team"}, nil, 0), cfg, flow)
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

func TestValidateWorkflowProfiles(t *testing.T) {
	stages := Map{}
	flow := func() []byte {
		return Body("Workflow", "team", "pipeline", Map{
			"phases":     []Map{{"name": "start", "phase": "Idle", "unit": "gate"}, {"name": "task", "phase": "Checking", "unit": "agent"}},
			"planStages": stages}, nil, 1).Content
	}
	for _, key := range []string{"default", "focused"} {
		stages[key] = Map{"stage": "verification", "nodes": []string{"start", "task"}, "transitions": []Map{{"from": "Idle", "to": "Checking", "on": "advance"}}}
	}
	mapping(stages["default"])["agents"] = Map{"task": Map{"agentRef": "Agent/global/shared", "agentWorkRef": "WorkScheme/global/check"}}
	calls := 0
	err := ValidateWorkflowProfiles(flow(), func(b []byte) error {
		var spec Map
		if err := repository.DecodeObjectSpec(b, &spec); err != nil {
			return err
		}
		if spec["planStages"] != nil || len(asList(spec["transitions"])) != 1 {
			t.Fatal("unprojected profile")
		}
		task := mapping(asList(spec["phases"])[1])
		if (task["agentWorkRef"] != nil) != (calls == 0) {
			t.Fatal("shared binding leaked into system input")
		}
		calls++
		return nil
	})
	if err != nil || calls != 2 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
	// An omitted private binding is legal at preview only.
	cfg := Body("SystemScheme", "app", "default", Map{"workflows": Map{"verification": "Workflow/team/pipeline"}, "workflowInputs": Map{"verification": Map{"profile": "focused"}}}, nil, 1)
	var spec Map
	if err := repository.DecodeObjectSpec(flow(), &spec); err != nil {
		t.Fatal(err)
	}
	spec["enabled"] = true
	if _, err := ExpandStageWorkflow(Body("Workflow", "team", "pipeline", spec, nil, 1), cfg, "app", "verification"); err == nil {
		t.Fatal("missing binding admitted at runtime")
	}
	for _, bad := range []Map{
		{"nodes": []string{"start", "unknown"}},
		{"nodes": []string{"task", "task"}},
		{"agents": Map{"task": Map{"agentRef": "Agent/global/shared", "agentWorkRef": "WorkScheme/private/check"}}},
		{"agents": Map{"obsolete": Map{}}},
		{"transitions": []Map{}},
	} {
		for k, v := range bad {
			profile := mapping(stages["focused"])
			old := profile[k]
			profile[k] = v
			if err := ValidateWorkflowProfiles(flow(), func([]byte) error { return nil }); err == nil {
				t.Fatalf("accepted %v", bad)
			}
			profile[k] = old
		}
	}
}
