package lifecycle

import (
	"slices"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

func groupFlow(scope, name string, enabled bool) *Object {
	profiles := Map{}
	for _, stage := range []string{"development", "deployment", "verification"} {
		profiles[stage] = Map{"stage": stage, "nodes": []string{"start", "task"}, "transitions": []Map{{"from": "Idle", "on": "advance", "to": "Executing"}}}
	}
	profiles["extra"] = profiles["development"]
	return Body("Workflow", scope, name, Map{"enabled": enabled, "phases": []Map{{"name": "start", "phase": "Idle", "unit": "gate"}, {"name": "task", "phase": "Executing", "unit": "agent"}}, "planStages": profiles}, nil, 0)
}

func TestGroupWorkflowPerStageWithSystemTaskInputs(t *testing.T) {
	ctx, r, graph := fixture(t)
	const ref = "Workflow/team/ship"
	put(t, ctx, r, groupFlow("team", "ship", true), groupFlow("team", "disabled", false), groupFlow("elsewhere", "ship", true), groupFlow("global", "ship", true))
	put(t, ctx, r, Body("ServiceDesc", "team", "team", Map{"goalRef": "team/docs/goal.md", "descRef": "team/docs/desc.md"}, nil, 0))
	for _, sys := range []string{"store", "inventory"} {
		inputs := Map{}
		for _, stage := range []string{"development", "deployment", "verification"} {
			inputs[stage] = Map{"agents": Map{"task": Map{"agentRef": "Agent/global/worker", "agentWorkRef": "WorkScheme/" + sys + "/" + stage}}}
		}
		if sys == "store" {
			mapping(inputs["development"])["profile"] = "extra"
		}
		put(t, ctx, r, Body("ServiceDesc", sys, sys, Map{"parent": "team", "initialState": "design", "schemeRef": "default"}, nil, 0),
			Body("SystemScheme", sys, "default", Map{"workflows": Map{}, "workflowInputs": inputs}, nil, 0))
	}
	g := graph()
	g.DeliveryBindings = func(o *Object, system string) (delivery.Bindings, error) {
		var spec Map
		if err := repository.DecodeObjectSpec(o.Content, &spec); err != nil {
			t.Fatal(err)
		}
		work := text(mapping(asList(spec["phases"])[1])["agentWorkRef"])
		if !strings.HasPrefix(work, "WorkScheme/"+system+"/") {
			t.Fatal("cross-system input", work)
		}
		return delivery.Bindings{WorkflowDigest: work}, nil
	}
	for _, sys := range []string{"store", "inventory"} {
		p, err := g.Plan(ctx, Request{Operation: "state", System: sys, State: "syncing"}, nil)
		if err != nil || len(p.Blockers) > 0 || len(p.Stages) != 4 || len(p.Objects()) != 0 || p.Delivery == nil {
			t.Fatalf("preview %v %v", err, p.Blockers)
		}
		if p.Stages[0].State != "SyncRequired" {
			t.Fatal("document sync replaced")
		}
		frozen, err := ReadPlan(p.Record(sys, 0))
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range frozen.Stages[1:] {
			b, ok := frozen.Delivery.Binding(ref, s.Kind)
			if !ok || s.Workflow != ref || s.WorkflowRevision != 1 || b.WorkflowDigest != "WorkScheme/"+sys+"/"+s.Kind {
				t.Fatalf("unreviewed input %+v %+v", s, b)
			}
			if _, err := ReviewedStage(ctx, r, "team", "ship", sys, s.Kind, b.StageScheme, b.Versions); err != nil {
				t.Fatal(err)
			}
			if _, err := ReviewedStage(ctx, r, "elsewhere", "ship", sys, s.Kind, b.StageScheme, b.Versions); err == nil {
				t.Fatal("foreign workflow accepted")
			}
		}
		info, _ := g.System(sys)
		if diff := g.DeliveryChanges(frozen, info); len(diff) > 0 {
			t.Fatal("spurious change", diff)
		}
		if revision := g.RevisionPlan(info, info.Root, "2", ""); len(revision.Blockers) > 0 || revision.Stages[1].Workflow != ref {
			t.Fatal("revision not inherited", revision.Blockers)
		}
	}
}

func TestGroupWorkflowConflictAndMissingInputs(t *testing.T) {
	ctx, r, graph := fixture(t)
	put(t, ctx, r, Body("ServiceDesc", "team", "team", Map{"goalRef": "team/docs/goal.md", "descRef": "team/docs/desc.md"}, nil, 0), Body("ServiceDesc", "app", "app", Map{"initialState": "design", "parent": "team", "schemeRef": "default"}, nil, 0), Body("SystemScheme", "app", "default", Map{"workflows": Map{}}, nil, 0), groupFlow("team", "one", true))
	plan := func(g *Graph) Plan {
		g.DeliveryBindings = func(*Object, string) (delivery.Bindings, error) {
			t.Fatal("unconfigured agent dispatched")
			return delivery.Bindings{}, nil
		}
		p, e := g.Plan(ctx, Request{Operation: "state", System: "app", State: "syncing", Task: true}, nil)
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	p := plan(graph())
	if p.Phase != "Blocked" || !strings.Contains(strings.Join(p.Blockers, " "), "workflowInputs.development.agents.task") || p.Stages[1].Workflow != "Workflow/team/one" {
		t.Fatalf("wrong input diagnosis %v", p.Blockers)
	}
	put(t, ctx, r, groupFlow("team", "two", true))
	p = plan(graph())
	if p.Phase != "Blocked" || !slices.ContainsFunc(p.Blockers, func(s string) bool {
		return strings.Contains(s, "Workflow/team/one") && strings.Contains(s, "Workflow/team/two")
	}) || p.Stages[1].Workflow != "" {
		t.Fatal("ambiguous group selected", p.Blockers)
	}
}

// A workflow with fully specified nodes needs no per-system workflowInputs.
func sharedGates(name string, kinds ...string) *Object {
	profiles := Map{}
	for _, k := range kinds {
		profiles[k] = Map{"stage": k, "nodes": []string{"start", "report"}, "transitions": []Map{{"from": "Idle", "on": "advance", "to": "Reporting"}}}
	}
	return Body("Workflow", "team", name, Map{"enabled": true, "planStages": profiles, "phases": []Map{{"name": "start", "phase": "Idle", "unit": "gate"}, {"name": "report", "phase": "Reporting", "unit": "gate"}}}, nil, 0)
}

func TestGroupBootstrapAndOperationsWithExplicitExceptions(t *testing.T) {
	ctx, r, read := fixture(t)
	put(t, ctx, r,
		Body("ServiceDesc", "team", "team", Map{"goalRef": "team/docs/goal.md", "descRef": "team/docs/desc.md"}, nil, 0),
		Body("ServiceDesc", "separate", "separate", Map{"goalRef": "separate/docs/goal.md", "descRef": "separate/docs/desc.md"}, nil, 0),
		sharedGates("prepare", "bootstrap"), sharedGates("ship", "development", "deployment", "verification"), sharedGates("maintain", "operations"), sharedGates("manual", "operations"),
		Body("Workflow", "global", "special", Map{"enabled": true}, nil, 0),
		Body("ChangeScheme", "team", "upkeep", Map{"triggers": []string{"SystemChannel"}, "inputKinds": []string{"ServiceInstance"}, "stages": []string{"operations", "verification"},
			"workflows": Map{"operations": "Workflow/team/maintain", "verification": "Workflow/team/ship"}}, nil, 0))
	for _, sys := range []string{"one", "two", "legacy", "foreign"} {
		group, bindings := "team", Map{}
		switch sys {
		case "two":
			bindings["verification"] = "Workflow/global/special"
		case "legacy":
			for _, k := range []string{"development", "deployment", "verification"} {
				bindings[k] = "Workflow/team/ship"
			}
		case "foreign":
			group = "separate"
		}
		put(t, ctx, r, Body("ServiceDesc", sys, sys, Map{"parent": group, "initialState": "design", "schemeRef": "default"}, nil, 0), Body("SystemScheme", sys, "default", Map{"workflows": bindings}, nil, 0))
	}
	g := read()
	g.DeliveryBindings = func(o *Object, system string) (delivery.Bindings, error) {
		return delivery.Bindings{WorkflowDigest: Hash([]string{ID(o), system})}, nil
	}
	for _, name := range []string{"one", "two", "legacy", "foreign"} {
		p, err := g.Plan(ctx, Request{Operation: "state", System: name, State: "syncing"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		sys, _ := g.System(name)
		op := g.RevisionPlan(sys, "ServiceInstance/"+name+"/primary", "1", "")
		if name == "foreign" {
			if len(p.Blockers) == 0 || op.Scheme != "" || p.Stages[1].Workflow != "" {
				t.Fatal("cross-group defaults", p, op)
			}
			continue
		}
		if len(p.Blockers) > 0 || len(op.Blockers) > 0 || len(p.Objects()) != 0 || p.Scheme != "" || p.TaskRef != "" {
			t.Fatal(p.Blockers, op.Blockers)
		}
		if name == "legacy" {
			if len(p.Stages) != 4 || p.Stages[1].Kind != "development" {
				t.Fatal("changed explicit chain", p.Stages)
			}
		} else if len(p.Stages) != 5 || p.Stages[1].Workflow != "Workflow/team/prepare" || p.Stages[1].SystemScope != "team" || p.Stages[2].Workflow != "Workflow/team/ship" {
			t.Fatal(p.Stages)
		}
		if op.Scheme != "ChangeScheme/team/upkeep" || len(op.Stages) != 2 || op.Stages[0].Workflow != "Workflow/team/maintain" || op.Stages[1].Kind != "verification" {
			t.Fatal(op.Stages, op.Scheme)
		}
		want := "Workflow/team/ship"
		if name == "two" {
			want = "Workflow/global/special"
		}
		if p.Stages[len(p.Stages)-1].Workflow != want || op.Stages[1].Workflow != want {
			t.Fatal("override lost", op.Stages)
		}
	}
}

func TestSystemChangeSchemeOverridesGroupPolicy(t *testing.T) {
	ctx, r, read := fixture(t)
	put(t, ctx, r,
		Body("ServiceDesc", "team", "team", Map{"goalRef": "team/docs/goal.md", "descRef": "team/docs/desc.md"}, nil, 0),
		Body("ServiceDesc", "shop", "shop", Map{"initialState": "design", "parent": "team", "schemeRef": "default"}, nil, 0),
		Body("SystemScheme", "shop", "default", Map{}, nil, 0),
		Body("ChangeScheme", "team", "upkeep", Map{"triggers": []string{"SystemChannel"}, "stages": []string{"operations", "verification"}}, nil, 0),
		Body("ChangeScheme", "shop", "check", Map{"triggers": []string{"SystemChannel"}, "stages": []string{"verification"}}, nil, 0),
		sharedGates("review", "verification"))
	g := read()
	g.DeliveryBindings = func(o *Object, system string) (delivery.Bindings, error) {
		return delivery.Bindings{WorkflowDigest: Hash(ID(o))}, nil
	}
	p, err := g.Plan(ctx, Request{Operation: "state", System: "shop", State: "syncing"}, nil)
	if err != nil || len(p.Blockers) > 0 || p.Scheme != "ChangeScheme/shop/check" || len(p.Stages) != 1 || p.Stages[0].Workflow != "Workflow/team/review" {
		t.Fatal(err, p.Scheme, p.Blockers)
	}
}

func TestGroupStageAgentDefaultsAreSharedOnly(t *testing.T) {
	flow := groupFlow("team", "ship", true)
	var spec Map
	if err := repository.DecodeObjectSpec(flow.Content, &spec); err != nil {
		t.Fatal(err)
	}
	pair := Map{"agentRef": "Agent/global/builder", "agentWorkRef": "WorkScheme/global/standard"}
	mapping(mapping(spec["planStages"])["development"])["agents"] = Map{"task": pair}
	for _, tc := range []struct{ common, override, want string }{
		{"global", "", "WorkScheme/global/standard"},
		{"global", "shop", "WorkScheme/shop/build"},
		{"global", "other", ""},
		{"other", "", ""},
		{"shop", "", ""},
	} {
		pair["agentWorkRef"] = "WorkScheme/" + tc.common + "/standard"
		cfg := Map{}
		if tc.override != "" {
			cfg["workflowInputs"] = Map{"development": Map{"agents": Map{"task": Map{"agentRef": "Agent/global/builder", "agentWorkRef": "WorkScheme/" + tc.override + "/build"}}}}
		}
		res, err := expandStageWorkflow(Body("Workflow", "team", "ship", spec, nil, 1), Body("SystemScheme", "shop", "default", cfg, nil, 1), "shop", "development", true)
		if tc.want == "" {
			if err == nil {
				t.Fatal("unexpectedly accepted", tc)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		var actual Map
		if err := repository.DecodeObjectSpec(res.Content, &actual); err != nil || mapping(asList(actual["phases"])[1])["agentWorkRef"] != tc.want {
			t.Fatal("incorrect task input", tc, err)
		}
	}
}
