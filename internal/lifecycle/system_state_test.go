package lifecycle

import (
	"slices"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func TestSystemLifecycleMatrix(t *testing.T) {
	want := map[string][]string{
		"design":    {"syncing", "waiting", "disable", "predelete"},
		"insync":    {"waiting", "syncing", "disable"},
		"syncing":   {"disable"},
		"outofsync": {"waiting", "syncing", "design", "disable"},
		"depending": {"syncing", "disable"},
		"waiting":   {"syncing", "disable", "design", "outofsync"},
		"disable":   {"design", "syncing", "predelete"},
		"predelete": {"disable", "delete"},
		"delete":    {},
	}
	rules := scheme.LifecycleRuleset()
	if len(rules.States) != len(want) || rules.Initial != "design" || rules.Approval.Mode != "auto" || rules.Approval.AuthLevel != 1 {
		t.Fatal(rules)
	}
	if rules.Assistance.MaxVersion != 100 || rules.Assistance.AutoApprove {
		t.Fatalf("assistance defaults: %+v", rules.Assistance)
	}
	for from, list := range want {
		for to := range want {
			if scheme.SystemTransition(from, to) != slices.Contains(list, to) {
				t.Fatalf("%s → %s", from, to)
			}
		}
	}
	if scheme.SystemTransition("x", "syncing") || scheme.SystemTransition("insync", "running") {
		t.Fatal("unknown state accepted")
	}
	q, ok, err := Command("/state system app --state=syncing --plan")
	if !ok || err != nil || q.State != "syncing" || q.System != "app" {
		t.Fatal(q, err)
	}
}
func TestSystemInputPolicy(t *testing.T) {
	ctx, r, read := fixture(t)
	put(t, ctx, r, Body("ServiceDesc", "app", "app", Map{"initialState": "design", "schemeRef": "default", "workflowScope": "app-wf"}, nil, 0), Body("SystemScheme", "app", "default", Map{"approval": Map{"mode": "human", "authLevel": 3}}, nil, 0), Body("ChangeScheme", "app", "docs", Map{"triggers": []string{"SystemChannel"}, "inputKinds": []string{"DesignDoc"}, "mode": "document"}, nil, 0))
	g := read()
	sys, _ := g.System("app")
	p := g.RevisionPlan(sys, "DesignDoc/x/systems/app/docs/a.md", "1", "")
	if sys.State != "design" || p.Loop.Mode != "human" || p.Loop.Level != 3 || len(p.Stages) != 1 || p.Stages[0].Kind != "document" || len(p.Blockers) != 0 {
		t.Fatal(p)
	}
	if other := g.RevisionPlan(sys, "Workflow/app/b", "1", ""); len(other.Stages) != 4 || len(other.Blockers) == 0 {
		t.Fatal(other)
	}
	sch, _ := scheme.Load([]byte(root))
	sch.EnableLifecycle()
	for _, r0 := range []string{"Workflow/app-wf/business", "ServiceDesc/app/app", "DesignDoc/shared/systems/app/docs/plan.md", "app"} {
		if Admission(ctx, r, sch, "", r0, "ManualRun") == "" {
			t.Fatal(r0)
		}
	}
	if Admission(ctx, r, sch, "", "Workflow/global/independent", "TimerTick") != "" {
		t.Fatal("unrelated work blocked")
	}
	if Admission(ctx, r, sch, "", "DesignDoc/other/readme.md", "SystemChannel") == "" {
		t.Fatal("direct channel bypass")
	}
	p.MarkFailed("binding")
	receipt := p.Record("app", 0)
	stored, err := ReadPlan(receipt)
	if err != nil || stored.Loop.State != "outofsync" || stored.Loop.Level != 3 {
		t.Fatal(stored, err)
	}
}

func TestTypedChangeSchemeOnlySelectsMatchingUpdate(t *testing.T) {
	ctx, repo, read := fixture(t)
	put(t, ctx, repo, initial("app"),
		Body("Workflow", "global", "inspect", Map{"enabled": true}, nil, 0),
		Body("SystemScheme", "app", "default", Map{"workflows": Map{"verification": "Workflow/global/inspect"}}, nil, 0),
		Body("ChangeScheme", "app", "check", Map{"triggers": []string{"SystemChannel"}, "inputKinds": []string{"ServiceInstance"}, "stages": []string{"verification"}}, nil, 0),
		Body("ChangeScheme", "app", "docs", Map{"triggers": []string{"SystemChannel"}, "inputKinds": []string{"DesignDoc"}, "mode": "document"}, nil, 0))
	g := read()
	sys, _ := g.System("app")
	for target, kind := range map[string]string{"DesignDoc/shared/systems/app/docs/a.md": "document", "ServiceInstance/app/live": "verification"} {
		p := g.RevisionPlan(sys, target, "v2", "")
		if len(p.Stages) != 1 || p.Stages[0].Kind != kind || len(p.Blockers) != 0 {
			t.Fatalf("%s: %+v %v", target, p.Stages, p.Blockers)
		}
	}
	p, err := g.Plan(ctx, Request{Operation: "state", System: "app", State: "syncing"}, nil)
	if err != nil || p.Scheme != "" || len(p.Stages) != 4 || p.Stages[1].Kind != "development" || p.Stages[2].Kind != "deployment" {
		t.Fatal(err, p.Scheme, p.Stages, p.Blockers)
	}
	// Even an explicit selection cannot use a type-specific plan without a changed input.
	p, err = g.Plan(ctx, Request{Operation: "state", System: "app", State: "syncing", Scheme: "ChangeScheme/app/check"}, nil)
	if err != nil || len(p.Blockers) == 0 || len(p.Stages) != 0 {
		t.Fatal("explicit mismatched rule", err, p.Stages, p.Blockers)
	}
}
