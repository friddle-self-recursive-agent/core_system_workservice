package apiserver

import (
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/report"
	"testing"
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
