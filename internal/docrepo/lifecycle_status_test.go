package docrepo

import (
	"strings"
	"testing"
)

func TestLifecycleReferenceActiveStatusEventsAuditAndPreserveDisabled(t *testing.T) {
	s, bus, ops, root := lifeFixture(t)
	ctx := t.Context()
	sha := docShaOf(t, s, lifeGuide)
	req := lifeRequest(sha)
	req.ReasonRef = "console:reference"

	res, err := s.Lifecycle(ctx, ActionReference, req)
	if err != nil || res.Action != ActionReference || res.DocStatus != "reference" {
		t.Fatalf("reference: %+v %v", res, err)
	}
	if side := sidecarHead(t, root, lifeGuide); !strings.Contains(side, "status: reference") {
		t.Fatalf("sidecar missing status: %q", side)
	}
	if len(bus.events) != 1 || bus.events[0].Action != ActionReference || bus.events[0].DocStatus != "reference" {
		t.Fatalf("event: %+v", bus.events)
	}
	if len(ops.rows) != 1 || ops.rows[0].Result != "ok" || ops.rows[0].PolicyDecisions != ActionReference {
		t.Fatalf("audit: %+v", ops.rows)
	}
	if d, _ := s.Read("core", lifeGuide); d.Sha != sha {
		t.Fatal("status change altered document body")
	}
	if again, err := s.Lifecycle(ctx, ActionReference, req); err != nil || again.Action != "noop" {
		t.Fatalf("idempotent reference: %+v %v", again, err)
	}
	// Disable then enable preserves reference.
	if res, err = s.Disable(ctx, req); err != nil || res.DocStatus != "disabled" {
		t.Fatalf("disable: %+v %v", res, err)
	}
	if res, err = s.Enable(ctx, req); err != nil || res.DocStatus != "reference" {
		t.Fatalf("enable must restore reference: %+v %v", res, err)
	}
	if res, err = s.Lifecycle(ctx, ActionActive, req); err != nil || res.Action != ActionActive || res.DocStatus != "active" {
		t.Fatalf("active: %+v %v", res, err)
	}
	if side := sidecarHead(t, root, lifeGuide); !strings.Contains(side, "status: active") {
		t.Fatalf("sidecar missing active: %q", side)
	}
}
