package lifecycle

import (
	"maps"
	"strings"
	"testing"
)

func TestQueuedDocumentReview(t *testing.T) {
	ctx, repo, snapshot := fixture(t)
	const ref = "Doc/app/request"
	const unrelated = "Provider/global/other"
	bindings := Map{"development": "Workflow/global/build", "deployment": "Workflow/global/build", "verification": "Workflow/global/build"}
	put(t, ctx, repo, initial("app"), initial("other"), Body("Workflow", "global", "build", Map{"enabled": true}, nil, 0),
		Body("RuleScheme", "global", SyncFlowPolicyName, Map{"syncFlow": Map{"maxSyncing": 1}}, nil, 0),
		Body("SystemScheme", "app", "default", Map{"approval": Map{"mode": "human"}, "workflows": bindings}, nil, 0),
		Body("Doc", "app", "request", Map{"topic": "summary"}, nil, 0))
	g := snapshot()
	sys, _ := g.System("app")
	pending := map[string]string{ref: "new", unrelated: "old"}
	waiting := g.WaitingPlan(sys, unrelated, nil, pending, nil, "direct", "2026-04-01", "update", "")
	waiting.Digest = Hash(waiting)
	put(t, ctx, repo, waiting.Record("app", 0))
	g = snapshot()
	q, ok, err := Command("/state system app --state=syncing --document=" + ref + " --plan")
	if err != nil || !ok || q.QueuedDocument != ref {
		t.Fatal(q, err)
	}
	plan, err := g.Plan(ctx, q, nil)
	if err != nil || plan.Phase != "Planned" || plan.Target != ref || plan.Ref == "" || plan.Loop.DocumentRevision != 1 || plan.Loop.Mode != "human" || len(plan.Stages) != 4 ||
		len(plan.Loop.Pending) != 0 || !maps.Equal(plan.Loop.Deferred, map[string]string{unrelated: "old"}) || !maps.Equal(g.Plans[0].Loop.Pending, pending) {
		t.Fatalf("%+v %v", plan, err)
	}
	for _, s := range plan.Stages {
		if s.Run != 0 || s.ApprovedBy != "" || s.PreapprovedBy != "" {
			t.Fatal(s)
		}
	}
	for _, bad := range []string{"Doc/other/request", "Doc/app/missing", unrelated} {
		other := q
		other.QueuedDocument = bad
		if _, err = g.Plan(ctx, other, nil); err == nil {
			t.Fatal("unexpected selection", bad)
		}
	}
	p, err := ReadPlan(plan.Record("app", 1))
	if err != nil {
		t.Fatal(err)
	}
	delete(p.Loop.Deferred, unrelated)
	p, err = ReadPlan(plan.Record("app", 1))
	if err != nil || p.Loop.Deferred[unrelated] != "old" || p.Loop.DocumentRevision != 1 {
		t.Fatal(p, err)
	}
	waiting.Loop.Pending["Doc/app/new"] = "third"
	put(t, ctx, repo, waiting.Record("app", 1))
	updated, err := snapshot().Plan(ctx, q, nil)
	if err != nil || updated.Digest == plan.Digest || !strings.Contains(updated.Changes[0], "2 项") {
		t.Fatal(updated, err)
	}
	put(t, ctx, repo, plan.Record("app", 0))
	other := Plan{Operation: "state", Loop: &SystemLoop{System: "other", State: "syncing", Sequence: 1}, Stages: []Stage{{State: "Running", Run: 8}}}
	other.Digest = Hash(other)
	put(t, ctx, repo, other.Record("other", 0))
	g = snapshot()
	if who, e := g.FullSubtree("app"); e != nil || who != "global" {
		t.Fatal(who, e)
	}
	if _, e := g.Plan(ctx, q, nil); e == nil {
		t.Fatal("stale selection accepted")
	}
}
