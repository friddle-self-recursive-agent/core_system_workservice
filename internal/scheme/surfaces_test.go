package scheme

import (
	"testing"
	"time"
)

func TestSurfacesOverOverlaysDeclaredLeaves(t *testing.T) {
	base := SurfacesConfig{
		Enabled: true, AllowedKinds: []string{"terminal", "web"}, TTL: time.Hour, TicketTTL: time.Hour,
		MaxActivePerRun: 4, SingleController: true, AllowTakeover: true,
		OpenDefault: "card", AutoPopup: "trusted", RequireUserGesture: true,
		AllowedExternalSchemes: []string{"https"}, BlockPrivateNetwork: true,
		DisplayDestination: true, ExternalAutoPopup: false,
	}
	sch := &Scheme{Spec: SpecBody{Runtime: map[string]any{"surfaces": map[string]any{
		"enabled":          true,
		"ttl":              "2h",
		"ticketTTL":        "30m",
		"maxActivePerRun":  8,
		"singleController": false,
		"allowTakeover":    false,
		"allowedKinds":     []any{"terminal", "web", "screen"},
		"open": map[string]any{
			"default":                "modal",
			"autoPopup":              "any",
			"requireUserGesture":     false,
			"allowedExternalSchemes": "https,http",
			"allowOrigins":           []any{"*.example.test", "docs.test"},
			"blockPrivateNetwork":    false,
			"displayDestination":     false,
		},
		"trust": map[string]any{"externalConnector": map[string]any{"autoPopup": true}},
	}}}}
	out := sch.SurfacesOver(base)
	if !out.Enabled || out.TTL != 2*time.Hour || out.TicketTTL != 30*time.Minute || out.MaxActivePerRun != 8 {
		t.Fatalf("scalar overlay = %+v", out)
	}
	if out.SingleController || out.AllowTakeover {
		t.Fatalf("bool overlay = %+v", out)
	}
	if len(out.AllowedKinds) != 3 || out.AllowedKinds[2] != "screen" {
		t.Fatalf("allowedKinds = %v", out.AllowedKinds)
	}
	if out.OpenDefault != "modal" || out.AutoPopup != "any" || out.RequireUserGesture ||
		out.BlockPrivateNetwork || out.DisplayDestination || !out.ExternalAutoPopup {
		t.Fatalf("open/trust overlay = %+v", out)
	}
	if len(out.AllowedExternalSchemes) != 2 || len(out.AllowOrigins) != 2 || out.AllowOrigins[0] != "*.example.test" {
		t.Fatalf("list overlays = %+v / %+v", out.AllowedExternalSchemes, out.AllowOrigins)
	}
	// Invalid enum values keep the base instead of silently widening policy.
	bad := &Scheme{Spec: SpecBody{Runtime: map[string]any{"surfaces": map[string]any{
		"open": map[string]any{"default": "teleport", "autoPopup": "always"},
	}}}}
	got := bad.SurfacesOver(base)
	if got.OpenDefault != "card" || got.AutoPopup != "trusted" {
		t.Fatalf("invalid enums overrode base: %+v", got)
	}
}
