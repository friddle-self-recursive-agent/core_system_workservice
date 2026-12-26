package lifecycle

import (
	"reflect"
	"slices"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/assistance"
)

func TestStatusesFastPathMatchesReadPlanAndRefreshesOnWrite(t *testing.T) {
	ctx, r, _ := fixture(t)
	p := Plan{
		Digest:    "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Operation: "sync", Target: "ServiceDesc/demo/demo", Phase: "Running",
		AssistVersion: 3,
		Environments:  []EnvironmentStatus{{Name: "dev", Status: "pending", Docs: []string{"DesignDoc/x/a.md"}}},
		Stages:        []Stage{{System: "demo", Kind: "development", State: "running", Run: 42, Workflow: "Workflow/global/dev"}},
		Loop: &SystemLoop{
			System: "demo", From: "outofsync", State: "syncing", Sequence: 2, Mode: "auto", Level: 1,
			Reason: "docs changed", Wave: "wave-1", QueuePosition: 2, QueuedRevisions: 1, LatestRevision: "abc",
			AssistVersion: 3, AssistDependsOn: []assistance.Dependency{{System: "sso", Version: 1, Report: "AssistantReport/sso/p1"}},
		},
	}
	put(t, ctx, r, p.Record("demo", 0))
	full, err := ReadPlan(p.Record("demo", 5))
	if err != nil {
		t.Fatal(err)
	}
	fast, err := readPlanStatus(p.Record("demo", 5))
	if err != nil {
		t.Fatal(err)
	}
	if fast.Phase != full.Phase || fast.AssistVersion != full.AssistVersion || !slices.Equal(fast.Stages, full.Stages) ||
		!reflect.DeepEqual(fast.Environments, full.Environments) || fast.Loop == nil || full.Loop == nil ||
		fast.Loop.State != full.Loop.State || fast.Loop.Sequence != full.Loop.Sequence ||
		fast.Loop.Wave != full.Loop.Wave || fast.Loop.QueuePosition != full.Loop.QueuePosition ||
		!slices.Equal(fast.Loop.AssistDependsOn, full.Loop.AssistDependsOn) {
		t.Fatalf("fast=%+v loop=%+v\nfull=%+v loop=%+v", fast, fast.Loop, full, full.Loop)
	}

	states, err := Statuses(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if s := states["demo"]; s.State != "syncing" || s.Sequence != 2 || s.Wave != "wave-1" || s.AssistVersion != 3 {
		t.Fatalf("initial status = %+v", s)
	}
	// Second read must use the cached snapshot without losing fields.
	states, err = Statuses(ctx, r)
	if err != nil || states["demo"].State != "syncing" || states["demo"].StageRun != 42 {
		t.Fatalf("cached status = %+v %v", states["demo"], err)
	}
	// Updating the plan bumps its resourceVersion and must invalidate the cache.
	p.Loop.State, p.Loop.Sequence, p.Loop.Reason = "insync", 3, "converged"
	put(t, ctx, r, p.Record("demo", 1))
	states, err = Statuses(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if s := states["demo"]; s.State != "insync" || s.Sequence != 3 || s.Reason != "converged" {
		t.Fatalf("refreshed status = %+v", s)
	}
}
