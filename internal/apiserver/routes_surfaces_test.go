package apiserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfacebridge"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfaces"
)

func surfaceTestManager(t *testing.T) *surfaces.Manager {
	t.Helper()
	mgr, err := surfaces.NewManager(surfaces.MemoryStore{}, surfaces.DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	mgr.SetDeclarationLookup(func(_ context.Context, connector string) (surfaces.Declaration, bool) {
		if connector != "conn" {
			return surfaces.Declaration{}, false
		}
		return surfaces.Declaration{Connector: "conn", TrustLevel: "external", Surfaces: []surfaces.DeclaredSurface{
			{Kind: surfaces.KindTerminal, Adapter: "pty", Capabilities: surfaces.DefaultCapabilities(surfaces.KindTerminal), Persistent: true},
			{Kind: surfaces.KindWeb, Adapter: "http-proxy", Capabilities: surfaces.DefaultCapabilities(surfaces.KindWeb)},
			{Kind: surfaces.KindScreen, Adapter: "frames", Capabilities: surfaces.DefaultCapabilities(surfaces.KindScreen)},
			{Kind: surfaces.KindDocument, Adapter: "file", Capabilities: surfaces.DefaultCapabilities(surfaces.KindDocument)},
			{Kind: surfaces.KindModel, Adapter: "file", Capabilities: surfaces.DefaultCapabilities(surfaces.KindModel)},
		}}, true
	})
	return mgr
}

func surfaceTestServer(t *testing.T, mgr *surfaces.Manager, token string, opts ...Option) *httptest.Server {
	t.Helper()
	bridge := surfacebridge.NewBridge(mgr)
	base := []Option{WithSurfaces(mgr, bridge, token)}
	base = append(base, opts...)
	handler := New(&scheme.Scheme{}, nil, nil, nil, nil, nil, nil, nil, nil, base...)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

func postSurfaceJSON(t *testing.T, url, token string, body any) (*http.Response, []byte) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp, out
}

func TestSurfaceHostTokenAndAuthGate(t *testing.T) {
	mgr := surfaceTestManager(t)
	srv := surfaceTestServer(t, mgr, "host-secret", WithAuthToken("user-secret"))
	// Host-facing route bypasses the user login gate but checks the host token.
	resp, body := postSurfaceJSON(t, srv.URL+"/v1/surface-hosts/register", "wrong", map[string]string{"connector": "conn", "provider": "machine-b"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong host token status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = postSurfaceJSON(t, srv.URL+"/v1/surface-hosts/register", "host-secret", map[string]string{"connector": "conn", "provider": "machine-b"})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "host_") {
		t.Fatalf("register status=%d body=%s", resp.StatusCode, body)
	}
	// User-facing read still requires authentication under the auth gate.
	resp, err := http.Get(srv.URL + "/v1/surfaces")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /v1/surfaces status=%d", resp.StatusCode)
	}
}

func TestSurfaceLinkRequestAndOpenRedirect(t *testing.T) {
	mgr := surfaceTestManager(t)
	srv := surfaceTestServer(t, mgr, "host-secret")
	body := map[string]any{
		"kind": "link", "connector": "conn", "provider": "machine-b", "title": "登录",
		"purpose": "auth", "target": "https://auth.example.test/login?state=opaque", "run": 9,
	}
	resp, raw := postSurfaceJSON(t, srv.URL+"/v1/surfaces/requests", "host-secret", body)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create link status=%d body=%s", resp.StatusCode, raw)
	}
	var created struct {
		Surface struct {
			ID     string `json:"id"`
			Policy struct {
				AutoPopup bool `json:"autoPopup"`
			} `json:"policy"`
			Target string `json:"target"`
		} `json:"surface"`
	}
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatal(err)
	}
	if created.Surface.ID == "" || created.Surface.Policy.AutoPopup {
		t.Fatalf("created link = %s", raw)
	}
	// Public detail never exposes the target URL.
	resp, err := http.Get(srv.URL + "/v1/surfaces/" + created.Surface.ID)
	if err != nil {
		t.Fatal(err)
	}
	detail, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if strings.Contains(string(detail), "/login") || strings.Contains(string(detail), "opaque") || strings.Contains(string(detail), `"target"`) {
		t.Fatalf("detail leaks target path/token: %s", detail)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err = client.Get(srv.URL + "/v1/surfaces/" + created.Surface.ID + "/open")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "https://auth.example.test/login?state=opaque" {
		t.Fatalf("open status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	// Private-network link is rejected before creation.
	resp, raw = postSurfaceJSON(t, srv.URL+"/v1/surfaces/requests", "host-secret", map[string]any{
		"kind": "link", "connector": "conn", "title": "bad", "target": "https://127.0.0.1/a", "run": 9,
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("private link status=%d body=%s", resp.StatusCode, raw)
	}
}

func TestSurfaceTerminalEndToEndOverHTTP(t *testing.T) {
	mgr := surfaceTestManager(t)
	srv := surfaceTestServer(t, mgr, "host-secret")
	// Register + connect a Host Bridge over the real HTTP/WS routes.
	_, regRaw := postSurfaceJSON(t, srv.URL+"/v1/surface-hosts/register", "host-secret", map[string]string{"connector": "conn", "provider": "machine-b"})
	var reg struct {
		HostID      string `json:"hostId"`
		ConnectPath string `json:"connectPath"`
	}
	if err := json.Unmarshal(regRaw, &reg); err != nil || reg.HostID == "" {
		t.Fatalf("register response: %s err=%v", regRaw, err)
	}
	host := surfacebridge.NewHost(surfacebridge.HostConfig{
		Connector: "conn", Provider: "machine-b",
		Adapters: []surfacebridge.Adapter{&surfacebridge.PTYAdapter{}},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + reg.ConnectPath
	hostWS, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer host-secret"}},
	})
	if err != nil {
		t.Fatalf("dial host ws: %v", err)
	}
	hostDone := make(chan error, 1)
	go func() { hostDone <- host.Run(ctx, surfacebridge.NewWSFrameConn(hostWS)) }()
	// Request a terminal surface via the connector-facing endpoint.
	reqBody := map[string]any{
		"kind": "terminal", "connector": "conn", "provider": "machine-b", "title": "终端",
		"purpose": "auth", "run": 77, "createdBy": "connector", "key": "auth:test:77",
		"request": map[string]any{"command": []string{"/bin/sh", "-c", "printf 'route-ready\\n'; cat"}},
	}
	resp, raw := postSurfaceJSON(t, srv.URL+"/v1/surfaces/requests", "host-secret", reqBody)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create terminal status=%d body=%s", resp.StatusCode, raw)
	}
	var created struct {
		Surface struct {
			ID string `json:"id"`
		} `json:"surface"`
	}
	if err := json.Unmarshal(raw, &created); err != nil || created.Surface.ID == "" {
		t.Fatalf("create terminal response: %s", raw)
	}
	id := created.Surface.ID
	select {
	case herr := <-hostDone:
		t.Fatalf("host ended early: %v", herr)
	default:
	}
	resp, raw = postSurfaceJSON(t, srv.URL+"/v1/surfaces/"+id+"/attach", "", map[string]string{"mode": "control"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("attach status=%d body=%s", resp.StatusCode, raw)
	}
	var att struct {
		Ticket string `json:"ticket"`
		Mode   string `json:"mode"`
	}
	_ = json.Unmarshal(raw, &att)
	if att.Ticket == "" || att.Mode != "control" {
		t.Fatalf("attach response: %s", raw)
	}
	streamURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/v1/surfaces/" + id + "/stream?ticket=" + att.Ticket + "&cols=80&rows=24"
	termWS, _, err := websocket.Dial(ctx, streamURL, nil)
	if err != nil {
		t.Fatalf("dial terminal ws: %v", err)
	}
	defer termWS.CloseNow()
	if err := termWS.Write(ctx, websocket.MessageBinary, []byte("route-input\n")); err != nil {
		t.Fatal(err)
	}
	got := ""
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && (!strings.Contains(got, "route-ready") || !strings.Contains(got, "route-input")) {
		rctx, rcancel := context.WithTimeout(ctx, 300*time.Millisecond)
		_, data, rerr := termWS.Read(rctx)
		rcancel()
		if rerr == nil {
			got += string(data)
		}
	}
	if !strings.Contains(got, "route-ready") || !strings.Contains(got, "route-input") {
		t.Fatalf("terminal output = %q", got)
	}
	// Close surface through the API; host connection stays healthy.
	resp, raw = postSurfaceJSON(t, srv.URL+"/v1/surfaces/"+id+"/close", "", map[string]string{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("close status=%d body=%s", resp.StatusCode, raw)
	}
}

func waitFor(t *testing.T, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func connectSurfaceHost(t *testing.T, srv *httptest.Server, host *surfacebridge.Host) context.Context {
	t.Helper()
	_, regRaw := postSurfaceJSON(t, srv.URL+"/v1/surface-hosts/register", "host-secret", map[string]string{"connector": "conn", "provider": "machine-b"})
	var reg struct {
		ConnectPath string `json:"connectPath"`
	}
	if err := json.Unmarshal(regRaw, &reg); err != nil || reg.ConnectPath == "" {
		t.Fatalf("register response: %s err=%v", regRaw, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + reg.ConnectPath
	ws, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer host-secret"}}})
	if err != nil {
		t.Fatalf("dial host ws: %v", err)
	}
	go func() { _ = host.Run(ctx, surfacebridge.NewWSFrameConn(ws)) }()
	time.Sleep(50 * time.Millisecond)
	return ctx
}

func TestSurfaceWebSocketProxyAndArtifactRoute(t *testing.T) {
	// WebSocket echo backend.
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		for {
			typ, data, err := ws.Read(r.Context())
			if err != nil {
				return
			}
			_ = ws.Write(r.Context(), typ, append([]byte("echo:"), data...))
		}
	}))
	defer echo.Close()
	dir := t.TempDir()
	docPath := filepath.Join(dir, "doc.html")
	_ = os.WriteFile(docPath, []byte("<h2>artifact-route</h2>"), 0o600)

	mgr := surfaceTestManager(t)
	srv := surfaceTestServer(t, mgr, "host-secret")
	host := surfacebridge.NewHost(surfacebridge.HostConfig{
		Connector: "conn", Provider: "machine-b",
		Adapters: []surfacebridge.Adapter{
			&surfacebridge.WebAdapter{Targets: map[string]string{"app": echo.URL}},
			&surfacebridge.DocumentAdapter{AllowedRoots: []string{dir}},
		},
	})
	ctx := connectSurfaceHost(t, srv, host)

	// WebSocket proxy through /v1/surfaces/{id}/proxy/<path>.
	webReq, _ := json.Marshal(map[string]any{"target": "app"})
	webS, err := mgr.Request(context.Background(), surfaces.Request{Kind: surfaces.KindWeb, Connector: "conn",
		Provider: "machine-b", Title: "WS 页", Run: 101, Request: webReq, CreatedBy: "connector"})
	if err != nil {
		t.Fatal(err)
	}
	_, raw := postSurfaceJSON(t, srv.URL+"/v1/surfaces/"+webS.ID+"/attach", "", map[string]string{"mode": "control"})
	var att struct {
		Ticket string `json:"ticket"`
	}
	_ = json.Unmarshal(raw, &att)
	if att.Ticket == "" {
		t.Fatalf("attach: %s", raw)
	}
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/v1/surfaces/" + webS.ID + "/proxy/ws?ticket=" + att.Ticket
	clientWS, wsResp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {srv.URL}}})
	if err != nil {
		detail := ""
		if wsResp != nil && wsResp.Body != nil {
			b, _ := io.ReadAll(wsResp.Body)
			detail = " body=" + string(b)
		}
		t.Fatalf("dial proxy ws: %v%s", err, detail)
	}
	defer clientWS.CloseNow()
	if err := clientWS.Write(ctx, websocket.MessageText, []byte("hello-ws")); err != nil {
		t.Fatal(err)
	}
	rctx, rcancel := context.WithTimeout(ctx, 3*time.Second)
	_, msg, err := clientWS.Read(rctx)
	rcancel()
	if err != nil || string(msg) != "echo:hello-ws" {
		t.Fatalf("ws echo = %q err=%v", msg, err)
	}

	// Document artifact route.
	docReq, _ := json.Marshal(map[string]any{"path": docPath})
	docS, err := mgr.Request(context.Background(), surfaces.Request{Kind: surfaces.KindDocument, Connector: "conn",
		Provider: "machine-b", Title: "文档", Run: 102, Request: docReq, CreatedBy: "connector"})
	if err != nil {
		t.Fatal(err)
	}
	_, raw = postSurfaceJSON(t, srv.URL+"/v1/surfaces/"+docS.ID+"/attach", "", map[string]string{})
	_ = json.Unmarshal(raw, &att)
	if att.Ticket == "" {
		t.Fatalf("attach doc: %s", raw)
	}
	resp, err := http.Get(srv.URL + "/v1/surfaces/" + docS.ID + "/artifact/?ticket=" + att.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "<h2>artifact-route</h2>" || !strings.Contains(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("artifact status=%d ct=%q body=%q", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
}
