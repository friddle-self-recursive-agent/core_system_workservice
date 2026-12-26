package lifecycle

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// A refresh replaces current plans with ones built from committed inputs.
func TestPlanRefresh(t *testing.T) {
	ctx, r, read := fixture(t)
	stages := Map{"document": "Workflow/global/deploy", "development": "Workflow/global/deploy", "deployment": "Workflow/global/deploy", "verification": "Workflow/global/deploy"}
	put(t, ctx, r,
		Body("ServiceDesc", "alpha", "alpha", Map{"initialState": "design", "schemeRef": "SystemScheme/alpha/default"}, nil, 0),
		Body("ServiceDesc", "grp", "grp", Map{"goalRef": "grp/docs/goal.md", "descRef": "grp/docs/desc.md", "initialState": "design"}, nil, 0),
		Body("ServiceDesc", "beta", "beta", Map{"initialState": "design", "schemeRef": "SystemScheme/beta/default", "parent": "grp"}, nil, 0),
		Body("ServiceDesc", "gamma", "gamma", Map{"initialState": "design", "schemeRef": "default"}, nil, 0),
		Body("ServiceDesc", "delta", "delta", Map{"initialState": "design"}, nil, 0),
		Body("SystemScheme", "alpha", "default", Map{"workflows": stages}, nil, 0),
		Body("SystemScheme", "beta", "default", Map{"workflows": stages}, nil, 0),
		Body("SystemScheme", "gamma", "default", Map{"workflows": stages}, nil, 0),
		Body("Workflow", "global", "deploy", Map{"enabled": true}, nil, 0))
	// Record one loop plan per system the way the engine does.
	record := func(system, state string, claimed ...Stage) Plan {
		t.Helper()
		st := []Stage{{System: system, Kind: schemelib.StageKindDocument, State: schemelib.StageStateSucceeded}, {System: system, Kind: schemelib.StageKindDevelopment, Workflow: "Workflow/global/deploy", State: schemelib.StageStateSucceeded, Run: 3}}
		st = append(st, claimed...)
		p := Plan{Operation: "update", Target: "ServiceDesc/" + system + "/" + system, Event: schemelib.EventTypeSystemChannel, Phase: schemelib.ChangePhaseNeedsReview, Systems: []string{system},
			Loop: &SystemLoop{System: system, Sequence: 2, From: "design", State: state, Mode: "auto", Level: 1}, Stages: st}
		p.Digest = Hash(p)
		put(t, ctx, r, p.Record(system, 0))
		return p
	}
	alpha := record("alpha", "syncing", Stage{System: "alpha", Kind: schemelib.StageKindDeployment, Workflow: "Workflow/global/deploy", State: schemelib.StageStateAwaitingEvidence, Run: 5})
	record("beta", "insync")
	record("gamma", "outofsync")
	plan := func(q Request) (Plan, error) { return read().Plan(ctx, q, nil) }
	blocked := func(p Plan, e error, want ...string) {
		t.Helper()
		if e != nil || p.Phase != schemelib.ChangePhaseBlocked || !slices.ContainsFunc(p.Blockers, func(b string) bool { return strings.Contains(b, want[0]) }) {
			t.Fatalf("want blocker %q: %+v %v", want[0], p, e)
		}
	}
	if _, e := plan(Request{Operation: "refresh", System: "delta"}); e == nil || !strings.Contains(e.Error(), "design") {
		t.Fatal("a design system has no plan to replace", e)
	}
	if _, e := plan(Request{Operation: "refresh", System: "missing"}); e == nil {
		t.Fatal("unknown system refreshed")
	}
	if _, e := plan(Request{Operation: "refresh"}); e == nil {
		t.Fatal("refresh without a target")
	}
	if _, e := plan(Request{Operation: "state", System: "beta", State: "syncing", Force: true}); e == nil {
		t.Fatal("force accepted outside refresh")
	}
	if _, e := plan(Request{Operation: "refresh", System: "beta", Group: "grp"}); e == nil {
		t.Fatal("system and group together")
	}
	if _, e := plan(Request{Operation: "refresh", Group: "none"}); e == nil {
		t.Fatal("empty group refreshed")
	}
	p, e := plan(Request{Operation: "refresh", System: "alpha"})
	blocked(p, e, "运行 #5")
	p, e = plan(Request{Operation: "refresh", System: "alpha", Force: true})
	if e != nil || p.Phase != schemelib.ChangePhasePlanned || !slices.Equal(p.Systems, []string{"alpha"}) || len(p.Blockers) != 0 || len(p.Stages) != 0 {
		t.Fatalf("%+v %v", p, e)
	}
	if !slices.ContainsFunc(p.Warnings, func(w string) bool { return strings.Contains(w, "放弃") }) || !slices.ContainsFunc(p.Changes, func(c string) bool { return strings.HasPrefix(c, "alpha · syncing → syncing") }) {
		t.Fatal(p)
	}
	p, e = plan(Request{Operation: "refresh", System: "*"})
	blocked(p, e, "运行 #5")
	if !slices.Equal(p.Systems, []string{"alpha", "beta", "gamma"}) || !slices.Contains(p.Warnings, "delta · design，跳过") {
		t.Fatalf("%+v %v", p, e)
	}
	p, e = plan(Request{Operation: "refresh", Group: "grp"})
	if e != nil || !slices.Equal(p.Systems, []string{"beta"}) || len(p.Blockers) != 0 {
		t.Fatalf("%+v %v", p, e)
	}
	// An unbindable system is reported, and only holds back a single refresh.
	if _, _, e = r.Write(ctx, Body("SystemScheme", "gamma", "default", Map{}, nil, 1), "tests", ""); e != nil {
		t.Fatal(e)
	}
	p, e = plan(Request{Operation: "refresh", System: "gamma"})
	blocked(p, e, "缺少")
	p, e = plan(Request{Operation: "refresh", System: "gamma", Force: true})
	blocked(p, e, "缺少")
	p, e = plan(Request{Operation: "refresh", System: "*"})
	if e != nil || !slices.Equal(p.Systems, []string{"alpha", "beta", "gamma"}) || !slices.ContainsFunc(p.Warnings, func(w string) bool {
		return strings.HasPrefix(w, "gamma · ") && strings.Contains(w, "缺少 development 工作流绑定")
	}) {
		t.Fatalf("%+v %v", p, e)
	}
	// The preview is stable while the replaced plan is unchanged, and a
	// change to that plan invalidates the earlier digest.
	first, e := plan(Request{Operation: "refresh", System: "beta"})
	if e != nil {
		t.Fatal(e)
	}
	again, _ := plan(Request{Operation: "refresh", System: "beta"})
	if first.Digest == "" || first.Digest != again.Digest {
		t.Fatal("stable preview changed")
	}
	alpha.Loop.Reason = "moved"
	put(t, ctx, r, alpha.Record("alpha", 1))
	q := Request{Operation: "refresh", System: "alpha", Force: true}
	before, _ := plan(q)
	alpha.Loop.Reason = "moved again"
	put(t, ctx, r, alpha.Record("alpha", 2))
	if after, _ := plan(q); before.Digest == "" || after.Digest == before.Digest {
		t.Fatal("a changed replaced plan must invalidate the preview")
	}
	if c, ok, err := Command("/refresh system alpha --force --plan"); err != nil || !ok || c.Operation != "refresh" || c.System != "alpha" || !c.Force {
		t.Fatal(c, ok, err)
	}
	if c, _, err := Command("/refresh system --group=grp --plan"); err != nil || c.System != "" || c.Group != "grp" {
		t.Fatal(c, err)
	}
	if c, _, err := Command("/refresh system * --plan"); err != nil || c.System != "*" {
		t.Fatal(c, err)
	}
	if _, ok, err := Command("/refresh system alpha --force --plan --confirm=x"); err == nil || !ok {
		t.Fatal("preview and confirm together")
	}
}

func TestRetryDelayRoundTrip(t *testing.T) {
	ctx, r, read := fixture(t)
	at := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	p := Plan{Operation: "update", Target: "ServiceDesc/unit/unit", Systems: []string{"unit"},
		Loop: &SystemLoop{System: "unit", Sequence: 1, State: "syncing", Mode: "auto", Level: 1, LaunchRetries: 2, RetryAt: at}}
	p.Digest = Hash(p)
	put(t, ctx, r, initial("unit"), p.Record("unit", 0))
	saved := read().Plans[0]
	if saved.Loop == nil || saved.Loop.LaunchRetries != 2 || saved.Loop.RetryAt != at {
		t.Fatal(saved.Loop)
	}
	var none *SystemLoop
	if none.RetryDelay(time.Now()) != 0 {
		t.Fatal("nil loop waits")
	}
	if d := saved.Loop.RetryDelay(time.Now()); d <= 0 || d > time.Hour {
		t.Fatal("retry delay", d)
	}
	if saved.Loop.RetryDelay(time.Now().Add(2*time.Hour)) != 0 {
		t.Fatal("expired backoff still waits")
	}
}
