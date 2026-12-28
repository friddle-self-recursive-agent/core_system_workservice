package apiserver

import (
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/report"
	"testing"
	"time"
)

func TestCollectorQueueDoesNotGrantApproval(t *testing.T) {
	s := report.Spec{System: "app", Target: "WorkloadBug/app/t"}
	ref := "Report/global/test"
	p := lc.Plan{Target: s.Target, Reports: []string{ref}, Loop: &lc.SystemLoop{System: s.System, State: "waiting", Mode: "auto", Pending: map[string]string{s.Target: ref}}}
	if !verifiedCollectorPlan(p, s, ref) {
		t.Fatal("valid queue entry")
	}
	p.Loop.Pending[s.Target] = "other"
	if verifiedCollectorPlan(p, s, ref) {
		t.Fatal("wrong ticket")
	}
	p.Loop.Pending[s.Target] = ref
	p.Stages = []lc.Stage{{Kind: "development"}}
	if verifiedCollectorPlan(p, s, ref) {
		t.Fatal("queued entry cannot execute")
	}
	p.Loop.State = "syncing"
	if verifiedCollectorPlan(p, s, ref) {
		t.Fatal("automatic mode")
	}
	p.Loop.Mode = "human"
	if !verifiedCollectorPlan(p, s, ref) {
		t.Fatal("reviewed plan")
	}
}

func TestCollectorEvidencePreservesOriginalTimestamp(t *testing.T) {
	instant := time.Date(2026, 1, 1, 12, 0, 0, 460000000, time.UTC)
	for _, stamp := range []string{"2026-01-01T12:00:00.460000+00:00", "2026-01-01T20:00:00.460+08:00", "2026-01-01T12:00:00.46Z"} {
		note := `{"source":"logs","finding":{"observedAt":"` + stamp + `"}}`
		src, got, err := collectorEvidence(note, instant)
		if err != nil || got != stamp || src != "logs" {
			t.Fatalf("received %q, %q, %v", src, got, err)
		}
		if _, _, err = collectorEvidence(note, instant.Add(time.Nanosecond)); err == nil {
			t.Fatal("changed instant accepted")
		}
	}
}
