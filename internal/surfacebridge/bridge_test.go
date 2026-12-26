package surfacebridge

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfaces"
)

func testDeclarationLookup(_ context.Context, connector string) (surfaces.Declaration, bool) {
	if connector != "conn" {
		return surfaces.Declaration{}, false
	}
	return surfaces.Declaration{Connector: "conn", TrustLevel: "trusted", Surfaces: []surfaces.DeclaredSurface{
		{Kind: surfaces.KindTerminal, Adapter: "pty", Capabilities: surfaces.DefaultCapabilities(surfaces.KindTerminal), Persistent: true},
		{Kind: surfaces.KindWeb, Adapter: "http-proxy", Capabilities: surfaces.DefaultCapabilities(surfaces.KindWeb)},
		{Kind: surfaces.KindScreen, Adapter: "frames", Capabilities: surfaces.DefaultCapabilities(surfaces.KindScreen)},
		{Kind: surfaces.KindDocument, Adapter: "file", Capabilities: surfaces.DefaultCapabilities(surfaces.KindDocument)},
		{Kind: surfaces.KindModel, Adapter: "file", Capabilities: surfaces.DefaultCapabilities(surfaces.KindModel)},
	}}, true
}

func startBridgeWithHost(t *testing.T, adapters []Adapter) (*surfaces.Manager, *Bridge, context.CancelFunc) {
	t.Helper()
	mgr, err := surfaces.NewManager(surfaces.MemoryStore{}, surfaces.DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	mgr.SetDeclarationLookup(testDeclarationLookup)
	bridge := NewBridge(mgr)
	hostID, err := bridge.RegisterHost("conn", "machine-b")
	if err != nil {
		t.Fatal(err)
	}
	host := NewHost(HostConfig{Connector: "conn", Provider: "machine-b", Adapters: adapters})
	a, b := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = host.Run(ctx, NewStdioFrameConn(b, b, b)) }()
	go func() { _ = bridge.ServeHost(ctx, hostID, NewStdioFrameConn(a, a, a)) }()
	t.Cleanup(cancel)
	if err := bridge.WaitHost(ctx, "conn", "machine-b", 5*time.Second); err != nil {
		t.Fatalf("host connect: %v", err)
	}
	return mgr, bridge, cancel
}

func TestTerminalSurfaceRoundTrip(t *testing.T) {
	mgr, bridge, _ := startBridgeWithHost(t, []Adapter{&PTYAdapter{}})
	ctx := context.Background()
	req, _ := json.Marshal(map[string]any{"command": []string{"/bin/sh", "-c", "printf 'ready\\n'; cat"}})
	s, err := mgr.Request(ctx, surfaces.Request{
		Kind: surfaces.KindTerminal, Connector: "conn", Provider: "machine-b", Title: "终端",
		Run: 42, Request: req, CreatedBy: "connector",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := bridge.EnsureOpen(ctx, s.ID); err != nil {
		t.Fatalf("ensure open: %v", err)
	}
	att, err := mgr.Attach(s.ID, "alice", "control")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := bridge.OpenTerminal(ctx, s.ID, att.Ticket, 80, 24)
	if err != nil {
		t.Fatalf("open terminal: %v", err)
	}
	defer sess.Close()
	if err := sess.Write([]byte("hello-bridge\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	got := readUntil(t, sess, "hello-bridge", 5*time.Second)
	if !strings.Contains(got, "ready") || !strings.Contains(got, "hello-bridge") {
		t.Fatalf("terminal output = %q", got)
	}
	if err := sess.Resize(100, 40); err != nil {
		t.Fatalf("resize: %v", err)
	}
	// Observer tickets can attach but input is rejected.
	obs, err := mgr.Attach(s.ID, "bob", "observe")
	if err != nil {
		t.Fatal(err)
	}
	osess, err := bridge.OpenTerminal(ctx, s.ID, obs.Ticket, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if err := osess.Write([]byte("nope\n")); err != ErrReadOnly {
		t.Fatalf("observer write err = %v", err)
	}
	osess.Close()
	sess.Close()
	time.Sleep(50 * time.Millisecond)
	gotS, _ := mgr.Get(s.ID)
	if gotS.State != surfaces.StateDetached {
		t.Fatalf("state after close = %s", gotS.State)
	}
}

func readUntil(t *testing.T, r io.Reader, needle string, timeout time.Duration) string {
	t.Helper()
	type result struct {
		data []byte
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		var buf []byte
		tmp := make([]byte, 4096)
		for {
			n, err := r.Read(tmp)
			buf = append(buf, tmp[:n]...)
			if err != nil || strings.Contains(string(buf), needle) {
				ch <- result{data: buf, err: err}
				return
			}
		}
	}()
	select {
	case res := <-ch:
		if res.err != nil && res.err != io.EOF && len(res.data) == 0 {
			t.Fatalf("read failed: %v", res.err)
		}
		return string(res.data)
	case <-time.After(timeout):
		t.Fatalf("timed out waiting for %q", needle)
		return ""
	}
}

func TestWebSurfaceProxy(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lab":
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
			w.Header().Set("X-Target", "ok")
			_, _ = io.WriteString(w, "hello-web:"+r.URL.Query().Get("x"))
		case "/echo":
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte(r.Method + ":" + string(body)))
		default:
			http.NotFound(w, r)
		}
	}))
	defer target.Close()
	mgr, bridge, _ := startBridgeWithHost(t, []Adapter{&WebAdapter{Targets: map[string]string{"app": target.URL}}})
	ctx := context.Background()
	req, _ := json.Marshal(map[string]any{"target": "app"})
	s, err := mgr.Request(ctx, surfaces.Request{
		Kind: surfaces.KindWeb, Connector: "conn", Provider: "machine-b", Title: "页面",
		Run: 7, Request: req, CreatedBy: "connector",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := bridge.EnsureOpen(ctx, s.ID); err != nil {
		t.Fatalf("ensure open: %v", err)
	}
	att, err := mgr.Attach(s.ID, "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := bridge.Proxy(ctx, s.ID, att.Ticket, ProxyRequest{
		Method: "GET", Path: "/lab?x=42", Headers: map[string][]string{"X-From": {"cored"}},
	})
	if err != nil {
		t.Fatalf("proxy get: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.Status != 200 || string(body) != "hello-web:42" || resp.Headers.Get("X-Target") != "ok" {
		t.Fatalf("proxy response status=%d body=%q headers=%v", resp.Status, body, resp.Headers)
	}
	resp2, err := bridge.Proxy(ctx, s.ID, att.Ticket, ProxyRequest{
		Method: "POST", Path: "/echo", Headers: map[string][]string{"Content-Type": {"text/plain"}},
		Body: strings.NewReader("payload-123"),
	})
	if err != nil {
		t.Fatalf("proxy post: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if string(body2) != "POST:payload-123" {
		t.Fatalf("echo body = %q", body2)
	}
	// Invalid ticket is rejected before touching the host.
	if _, err := bridge.Proxy(ctx, s.ID, "bogus", ProxyRequest{Method: "GET", Path: "/lab"}); err == nil {
		t.Fatal("bogus ticket should be rejected")
	}
}

func TestUnknownAdapterRejectsOpen(t *testing.T) {
	mgr, bridge, _ := startBridgeWithHost(t, []Adapter{}) // host declares no adapters
	ctx := context.Background()
	s, err := mgr.Request(ctx, surfaces.Request{
		Kind: surfaces.KindTerminal, Connector: "conn", Provider: "machine-b", Title: "终端", Run: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	err = bridge.EnsureOpen(ctx, s.ID)
	if err == nil || !strings.Contains(err.Error(), "unsupported_kind") {
		t.Fatalf("ensure open err = %v", err)
	}
	got, _ := mgr.Get(s.ID)
	if got.State != surfaces.StateFailed || got.Reason != "unsupported_kind" {
		t.Fatalf("state=%s reason=%s", got.State, got.Reason)
	}
}

func TestHostListenersRejectCrossOrigin(t *testing.T) {
	// WebAdapter refuses non-loopback targets even if a request tries to use one.
	_, err := (&WebAdapter{}).Open(context.Background(), "s1", json.RawMessage(`{"target":"http://example.com/"}`))
	if err == nil {
		t.Fatal("non-loopback web target must be rejected")
	}
}
