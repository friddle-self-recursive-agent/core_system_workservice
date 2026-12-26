package lifecycle

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/assistance"
)

func service(name, parent string, directEdit bool) *Object {
	spec := Map{"goalRef": name + "/docs/goal.md", "descRef": name + "/docs/desc.md"}
	if parent != "" {
		spec["parent"] = parent
	}
	if directEdit {
		spec["directEdit"] = true
	}
	return Body("ServiceDesc", name, name, spec, nil, 0)
}

func report(t *testing.T, target, source string, version int, status string) *Object {
	t.Helper()
	return assistance.Body(source, "assist-"+target+"-"+source+"-v"+itoa(version),
		assistance.Spec{Target: target, Source: source, Version: version, Status: status, Summary: "assist " + target})
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestAssistanceDependenciesAndPlans(t *testing.T) {
	ctx, r, read := fixture(t)
	put(t, ctx, r,
		service("a", "", false), service("b", "a", false),
		service("c", "", false), service("d", "c", true), service("e", "", false))
	// Same system tree scope and directEdit reports are directly allowed.
	put(t, ctx, r, report(t, "a", "b", 1, assistance.StatusPending), report(t, "d", "c", 1, assistance.StatusPending),
		report(t, "c", "e", 1, assistance.StatusPending), report(t, "b", "c", 2, assistance.StatusPending))
	g := read()
	if !g.SameSystemTree("a", "b") || g.SameSystemTree("c", "e") || !g.DirectEditSystem("d") || g.DirectEditSystem("a") {
		t.Fatalf("tree/directEdit projection: %v %v %v %v", g.SameSystemTree("a", "b"), g.SameSystemTree("c", "e"), g.DirectEditSystem("d"), g.DirectEditSystem("a"))
	}
	st := g.AssistanceState()
	if len(st.Pending["a"]) != 0 || len(st.Pending["d"]) != 0 {
		t.Fatalf("same-group/directEdit report produced dependency: %+v", st.Pending)
	}
	if deps := st.Pending["c"]; len(deps) != 1 || deps[0].System != "e" || deps[0].Version != 1 || deps[0].Report == "" {
		t.Fatalf("pending c=%+v", deps)
	}
	if deps := st.Pending["b"]; len(deps) != 1 || deps[0].System != "c" || deps[0].Version != 2 {
		t.Fatalf("pending b=%+v", deps)
	}
	if st.Obligations["e"] != 1 || st.Obligations["c"] != 2 || g.PendingObligationVersion("c") != 2 {
		t.Fatalf("obligations=%+v", st.Obligations)
	}

	// Completion of version 2 satisfies the pending edge from c to b.
	doneReport := report(t, "b", "c", 2, assistance.StatusCompleted)
	if old, err := r.Get(ctx, "AssistantReport", "c", doneReport.Name); err != nil {
		t.Fatal(err)
	} else {
		doneReport.ResourceVersion = old.ResourceVersion
	}
	put(t, ctx, r, doneReport)
	g = read()
	st = g.AssistanceState()
	if len(st.Pending["b"]) != 0 || st.Obligations["c"] != 0 {
		t.Fatalf("completed v2 did not satisfy: %+v %+v", st.Pending, st.Obligations)
	}

	// Depending plan carries version and dependency; it becomes the state receipt.
	sys, _ := g.System("c")
	p := g.DependingPlan(sys, st.Pending["c"], DependencyVersion(st.Pending["c"]), "test")
	if p.Operation != "assist" || p.Loop == nil || p.Loop.State != "depending" || p.Loop.AssistVersion != 1 ||
		p.AssistVersion != 1 || len(p.Loop.AssistDependsOn) != 1 || p.Loop.AssistDependsOn[0].System != "e" || p.Digest == "" {
		t.Fatalf("depending plan=%+v", p)
	}
	put(t, ctx, r, p.Record("c", 0))
	g = read()
	sys, _ = g.System("c")
	if sys.State != "depending" || sys.AssistVersion != 1 || len(sys.AssistDependsOn) != 1 || len(g.AssistanceState().Pending["c"]) != 1 {
		t.Fatalf("depending state=%+v", sys.SystemStatus)
	}
	rp := g.ResumeAssistPlan(sys, 1, "test")
	if rp.Loop == nil || rp.Loop.State != "syncing" || rp.Loop.From != "depending" || rp.Loop.AssistVersion != 1 ||
		rp.AssistVersion != 1 || rp.Digest == p.Digest || len(rp.Loop.AssistDependsOn) != 0 {
		t.Fatalf("resume plan=%+v", rp)
	}

	// A completed versioned run is persisted in the ChangePlan receipt.
	done := Plan{Operation: "state", Target: "ServiceDesc/e/e", Phase: "Completed", Systems: []string{"e"}, Digest: Hash("e-done"),
		Loop: &SystemLoop{System: "e", State: "insync", Sequence: 1, Mode: "auto", Level: 1, AssistVersion: 2}}
	put(t, ctx, r, done.Record("e", 0))
	g = read()
	if got := g.CompletedAssistVersions()["e"]; got != 2 {
		t.Fatalf("completed version=%d", got)
	}
	// e completed v2, so c's pending v1 dependency is satisfied.
	if st = g.AssistanceState(); len(st.Pending["c"]) != 0 {
		t.Fatalf("completed run did not satisfy c: %+v", st.Pending)
	}
}

func TestAssistanceCycleInGraph(t *testing.T) {
	ctx, r, read := fixture(t)
	put(t, ctx, r, service("a", "ga", false), service("b", "gb", false),
		report(t, "a", "b", 1, assistance.StatusPending), report(t, "b", "a", 1, assistance.StatusPending))
	g := read()
	st := g.AssistanceState()
	if len(st.Cycle) == 0 || !strings.Contains(strings.Join(st.Cycle, "→"), "a") {
		t.Fatalf("cycle=%v", st.Cycle)
	}
}
