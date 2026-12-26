package surfaces

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func codeOf(err error) string {
	var se *Error
	if errors.As(err, &se) {
		return se.Code
	}
	return ""
}

func declarationLookup(decls map[string]Declaration) func(context.Context, string) (Declaration, bool) {
	return func(_ context.Context, connector string) (Declaration, bool) {
		d, ok := decls[connector]
		return d, ok
	}
}

func TestParseDeclarationExplicitAndLegacy(t *testing.T) {
	raw := []byte(`
apiVersion: core/v1
kind: ConnectorOps
metadata: {name: connectops-agent-codex, scope: global}
spec:
  trustLevel: external
  config: {binary: connectops-agent, terminalOp: codex-resume}
  surfaces:
    - kind: terminal
      adapter: pty
      entry: codex-resume
      capabilities: [view, control, resize, reattach]
      persistent: true
    - kind: web
      adapter: http-proxy
      entry: surface-web
      targets: [loopback]
  reverseHost: {enabled: true}
`)
	decl, err := ParseDeclaration("connectops-agent-codex", raw)
	if err != nil {
		t.Fatal(err)
	}
	if decl.TrustLevel != "external" || !decl.ReverseHostEnabled {
		t.Fatalf("declaration = %+v", decl)
	}
	if !decl.Supports(KindTerminal, "pty") || !decl.Supports(KindWeb, "") {
		t.Fatalf("declared kinds missing: %+v", decl.Surfaces)
	}
	if decl.Supports(KindScreen, "") {
		t.Fatal("undeclared kind must not be supported")
	}
	legacy := Declaration{}
	legacyRaw := []byte("spec:\n  config: {terminalOp: codex-resume}\n")
	legacy, err = ParseDeclaration("legacy", legacyRaw)
	if err != nil || !legacy.Supports(KindTerminal, "pty") {
		t.Fatalf("legacy terminalOp not mapped: %+v err=%v", legacy, err)
	}
	if _, err := ParseDeclaration("bad", []byte("spec:\n  surfaces:\n    - {kind: hologram, adapter: x}\n")); err == nil {
		t.Fatal("unknown kind must be rejected")
	}
	if _, err := ParseDeclaration("bad", []byte("spec:\n  surfaces:\n    - {kind: terminal, adapter: pty, capabilities: [teleport]}\n")); err == nil {
		t.Fatal("unknown capability must be rejected")
	}
}

func TestRequestRequiresDeclarationAndIdempotency(t *testing.T) {
	m, err := NewManager(MemoryStore{}, DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	decl := Declaration{Connector: "conn-a", TrustLevel: "external", Surfaces: []DeclaredSurface{
		{Kind: KindTerminal, Adapter: "pty", Entry: "surface-terminal",
			Capabilities: DefaultCapabilities(KindTerminal), Persistent: true},
	}}
	m.SetDeclarationLookup(declarationLookup(map[string]Declaration{"conn-a": decl}))
	_, err = m.Request(context.Background(), Request{Kind: KindTerminal, Connector: "conn-missing", Title: "t", Run: 1})
	if codeOf(err) != "unsupported_kind" {
		t.Fatalf("expected unsupported_kind, got %v", err)
	}
	ctx := context.Background()
	req := Request{Kind: KindTerminal, Connector: "conn-a", Title: "Codex 登录", Purpose: PurposeAuth,
		Run: 7, Key: "auth:codex:7", CreatedBy: "connector"}
	s, err := m.Request(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if s.State != StateRequested || s.Adapter != "pty" || !s.Control.UserOnly || s.Control.Mode != ControlUser {
		t.Fatalf("surface = %+v", s)
	}
	if s.Policy.AllowExternalOpen || s.Policy.OpenMode != "card" || s.Policy.AutoPopup {
		t.Fatalf("unexpected policy view: %+v", s.Policy)
	}
	same, err := m.Request(ctx, req)
	if err != nil || same.ID != s.ID {
		t.Fatalf("idempotency failed: same=%v err=%v", same, err)
	}
	_, err = m.Request(ctx, Request{Kind: KindScreen, Connector: "conn-a", Title: "x"})
	if codeOf(err) != "unsupported_kind" {
		t.Fatalf("expected unsupported_kind, got %v", err)
	}
}

func TestAttachTicketLifecycleAndControl(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	m, _ := NewManager(MemoryStore{}, DefaultPolicy())
	m.SetClock(func() time.Time { return now })
	decl := Declaration{Connector: "conn", TrustLevel: "external", Surfaces: []DeclaredSurface{
		{Kind: KindWeb, Adapter: "http-proxy", Capabilities: DefaultCapabilities(KindWeb)},
	}}
	m.SetDeclarationLookup(declarationLookup(map[string]Declaration{"conn": decl}))
	s, err := m.Request(context.Background(), Request{Kind: KindWeb, Connector: "conn", Title: "Preview", Run: 3})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Attach(s.ID, "alice", "control"); codeOf(err) != "not_ready" {
		t.Fatalf("attach before ready: %v", err)
	}
	if err := m.MarkReady(s.ID, map[string]any{"width": 1280, "target": "http://127.0.0.1:9"}); err != nil {
		t.Fatal(err)
	}
	ready, _ := m.Get(s.ID)
	if ready.State != StateReady || ready.Meta["target"] != nil || ready.Meta["width"] == nil {
		t.Fatalf("ready surface meta not filtered: %+v", ready.Meta)
	}
	att, err := m.Attach(s.ID, "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	if att.Mode != "control" || att.Ticket == "" || att.ProxyPath == "" || att.Control.Controller != "alice" {
		t.Fatalf("attach result = %+v", att)
	}
	info, err := m.ValidateTicket(att.Ticket)
	if err != nil || info.SurfaceID != s.ID || info.User != "alice" || info.Mode != "control" {
		t.Fatalf("ticket validation = %+v err=%v", info, err)
	}
	if _, err := m.Attach(s.ID, "bob", "control"); codeOf(err) != "busy" {
		t.Fatalf("second controller should be busy: %v", err)
	}
	obs, err := m.Attach(s.ID, "bob", "observe")
	if err != nil || obs.Mode != "observe" {
		t.Fatalf("observer attach: %+v err=%v", obs, err)
	}
	if _, err := m.Control(s.ID, "bob", "pause"); err == nil {
		t.Fatal("observer should not pause")
	}
	released, err := m.Control(s.ID, "alice", "release")
	if err != nil || released.Control.Controller != "" {
		t.Fatalf("release: %+v err=%v", released, err)
	}
	taken, err := m.Control(s.ID, "bob", "take")
	if err != nil || taken.Control.Controller != "bob" || taken.Control.Mode != ControlUser {
		t.Fatalf("take: %+v err=%v", taken, err)
	}
	m.Detach(s.ID)
	m.Detach(s.ID)
	detached, _ := m.Get(s.ID)
	if detached.State != StateDetached {
		t.Fatalf("state after detach = %s", detached.State)
	}
	// Expiry reaps tickets and surfaces.
	now = now.Add(2 * time.Hour)
	if _, err := m.ValidateTicket(att.Ticket); err == nil {
		t.Fatal("expired ticket should be rejected")
	}
	if _, err := m.Get(s.ID); err != nil {
		t.Fatal(err)
	}
	expired, _ := m.Get(s.ID)
	if expired.State != StateExpired {
		t.Fatalf("state after expiry = %s", expired.State)
	}
	if _, err := m.Attach(s.ID, "alice", ""); codeOf(err) != "closed" {
		t.Fatalf("attach expired: %v", err)
	}
}

func TestLinkPolicyAndRedaction(t *testing.T) {
	m, _ := NewManager(MemoryStore{}, DefaultPolicy())
	m.SetDeclarationLookup(declarationLookup(map[string]Declaration{
		"conn": {Connector: "conn", TrustLevel: "external", Surfaces: []DeclaredSurface{
			{Kind: KindLink, Adapter: "url", Capabilities: nil},
		}},
	}))
	ctx := context.Background()
	_, err := m.Request(ctx, Request{Kind: KindLink, Connector: "conn", Title: "login", Target: "http://example.com", Run: 1})
	if codeOf(err) != "policy_denied" {
		t.Fatalf("http link must be denied: %v", err)
	}
	_, err = m.Request(ctx, Request{Kind: KindLink, Connector: "conn", Title: "login", Target: "https://127.0.0.1/x", Run: 1})
	if codeOf(err) != "policy_denied" {
		t.Fatalf("private link must be denied: %v", err)
	}
	_, err = m.Request(ctx, Request{Kind: KindLink, Connector: "conn", Title: "login", Target: "https://user:pw@example.com/", Run: 1})
	if codeOf(err) != "policy_denied" {
		t.Fatalf("credential URL must be denied: %v", err)
	}
	s, err := m.Request(ctx, Request{Kind: KindLink, Connector: "conn", Title: "登录", Purpose: PurposeAuth,
		Target: "https://auth.example.com/login?state=secret", Run: 2, CreatedBy: "connector"})
	if err != nil {
		t.Fatal(err)
	}
	view := Public(s)
	raw, _ := json.Marshal(view)
	if strings.Contains(string(raw), "auth.example.com/login") || strings.Contains(string(raw), "target") {
		t.Fatalf("public projection leaks target URL: %s", raw)
	}
	if s.Policy.AutoPopup {
		t.Fatal("external connector link must not auto popup")
	}
	target, err := m.OpenTarget(s.ID)
	if err != nil || target != "https://auth.example.com/login?state=secret" {
		t.Fatalf("open target = %q err=%v", target, err)
	}
	// Trusted connector + policy trusted can auto popup; external never can.
	m2, _ := NewManager(MemoryStore{}, DefaultPolicy())
	m2.SetDeclarationLookup(declarationLookup(map[string]Declaration{
		"trusted-conn": {Connector: "trusted-conn", TrustLevel: "trusted", Surfaces: []DeclaredSurface{
			{Kind: KindTerminal, Adapter: "pty", Capabilities: DefaultCapabilities(KindTerminal)},
		}},
		"external-conn": {Connector: "external-conn", TrustLevel: "external", Surfaces: []DeclaredSurface{
			{Kind: KindTerminal, Adapter: "pty", Capabilities: DefaultCapabilities(KindTerminal)},
		}},
	}))
	t2, err := m2.Request(ctx, Request{Kind: KindTerminal, Connector: "trusted-conn", Title: "t", Run: 1})
	if err != nil || !t2.Policy.AutoPopup {
		t.Fatalf("trusted surface should allow auto popup: %+v err=%v", t2, err)
	}
	ext, err := m2.Request(ctx, Request{Kind: KindTerminal, Connector: "external-conn", Title: "e", Run: 2})
	if err != nil || ext.Policy.AutoPopup {
		t.Fatalf("external surface must not auto popup: %+v err=%v", ext, err)
	}
}

func TestFileStorePersistsPublicMetadata(t *testing.T) {
	dir := t.TempDir()
	store, err := NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(store, DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	m.SetDeclarationLookup(declarationLookup(map[string]Declaration{
		"conn": {Connector: "conn", TrustLevel: "external", Surfaces: []DeclaredSurface{
			{Kind: KindLink, Adapter: "url"},
		}},
	}))
	s, err := m.Request(context.Background(), Request{Kind: KindLink, Connector: "conn", Title: "x", Target: "https://example.com/a", Run: 9})
	if err != nil {
		t.Fatal(err)
	}
	m2, err := NewManager(store, DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	got, err := m2.Get(s.ID)
	if err != nil || got.Title != "x" || got.Target != "https://example.com/a" {
		t.Fatalf("restored surface = %+v err=%v", got, err)
	}
	if _, err := m2.ValidateTicket("not-a-ticket"); codeOf(err) != "permission_denied" {
		t.Fatalf("bogus ticket must be denied: %v", err)
	}
}

func TestHostOfflineMarksUnavailable(t *testing.T) {
	m, _ := NewManager(MemoryStore{}, DefaultPolicy())
	m.SetDeclarationLookup(declarationLookup(map[string]Declaration{
		"conn": {Connector: "conn", TrustLevel: "external", Surfaces: []DeclaredSurface{
			{Kind: KindTerminal, Adapter: "pty", Capabilities: DefaultCapabilities(KindTerminal)},
		}},
	}))
	s, err := m.Request(context.Background(), Request{Kind: KindTerminal, Connector: "conn", Provider: "machine-b", Title: "t", Run: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.MarkReady(s.ID, nil); err != nil {
		t.Fatal(err)
	}
	if n := m.HostOffline("conn", "machine-b"); n != 1 {
		t.Fatalf("offline count=%d", n)
	}
	got, _ := m.Get(s.ID)
	if got.State != StateUnavailable || got.Reason != "host_offline" {
		t.Fatalf("surface state=%s reason=%s", got.State, got.Reason)
	}
	if _, err := m.Attach(s.ID, "alice", ""); codeOf(err) != "host_offline" {
		t.Fatalf("attach offline: %v", err)
	}
}

func TestDynamicPolicySourceHotReload(t *testing.T) {
	m, _ := NewManager(MemoryStore{}, DefaultPolicy())
	decl := Declaration{Connector: "conn", TrustLevel: "external", Surfaces: []DeclaredSurface{
		{Kind: KindTerminal, Adapter: "pty", Capabilities: DefaultCapabilities(KindTerminal)},
	}}
	m.SetDeclarationLookup(declarationLookup(map[string]Declaration{"conn": decl}))
	enabled := true
	m.SetPolicySource(func() Policy {
		p := DefaultPolicy()
		p.Enabled = enabled
		p.OpenModeDefault = "card"
		if !enabled {
			p.AutoPopup = "never"
		}
		return p
	})
	ctx := context.Background()
	if _, err := m.Request(ctx, Request{Kind: KindTerminal, Connector: "conn", Title: "ok", Run: 1}); err != nil {
		t.Fatal(err)
	}
	enabled = false
	if _, err := m.Request(ctx, Request{Kind: KindTerminal, Connector: "conn", Title: "denied", Run: 2}); codeOf(err) != "policy_denied" {
		t.Fatalf("disabled policy err = %v", err)
	}
	if m.Policy().Enabled {
		t.Fatal("Policy() did not read the dynamic source")
	}
}
