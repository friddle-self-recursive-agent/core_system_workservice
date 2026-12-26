package surfacebridge

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfaces"
)

func writeTestPNG(t *testing.T, path string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	for x := 0; x < 4; x++ {
		for y := 0; y < 3; y++ {
			img.Set(x, y, color.RGBA{R: uint8(40 * x), G: uint8(60 * y), B: 180, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestScreenSurfaceFramesAndInput(t *testing.T) {
	dir := t.TempDir()
	pngPath := filepath.Join(dir, "frame.png")
	writeTestPNG(t, pngPath)
	eventsPath := filepath.Join(dir, "events.jsonl")
	// Input command consumes JSON lines and appends them to a file.
	inputCmd := []string{"/bin/sh", "-c", "cat >> " + eventsPath}
	mgr, bridge, _ := startBridgeWithHost(t, []Adapter{&ScreenAdapter{}})
	ctx := context.Background()
	req, _ := json.Marshal(map[string]any{
		"capture": []string{"/bin/sh", "-c", "cat " + pngPath}, "input": inputCmd, "intervalMs": 80,
	})
	s, err := mgr.Request(ctx, surfaces.Request{
		Kind: surfaces.KindScreen, Connector: "conn", Provider: "machine-b", Title: "屏幕",
		Run: 11, Request: req, CreatedBy: "connector",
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
	sess, err := bridge.OpenScreen(ctx, s.ID, att.Ticket)
	if err != nil {
		t.Fatalf("open screen: %v", err)
	}
	frame, err := sess.ReadFrame(ctx)
	if err != nil || len(frame) < 17 {
		t.Fatalf("frame=%d err=%v", len(frame), err)
	}
	if frame[0] != 1 || binary.BigEndian.Uint32(frame[1:5]) != 4 || binary.BigEndian.Uint32(frame[5:9]) != 3 {
		t.Fatalf("frame header = %v", frame[:9])
	}
	if _, _, err := image.DecodeConfig(bytes.NewReader(frame[9:])); err != nil {
		t.Fatalf("frame payload is not an image: %v", err)
	}
	if err := sess.SendInput([]InputEvent{{Type: "pointer", Action: "down", X: 12, Y: 7, Button: 0}}); err != nil {
		t.Fatalf("send input: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		raw, rerr := os.ReadFile(eventsPath)
		if rerr == nil && strings.Contains(string(raw), `"action":"down"`) && strings.Contains(string(raw), `"x":12`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("input event not delivered: %q err=%v", raw, rerr)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Observer tickets are read-only.
	obs, err := mgr.Attach(s.ID, "bob", "observe")
	if err != nil {
		t.Fatal(err)
	}
	osess, err := bridge.OpenScreen(ctx, s.ID, obs.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	if err := osess.SendInput([]InputEvent{{Type: "key", Action: "down", Code: "KeyA", Key: "a"}}); err != ErrReadOnly {
		t.Fatalf("observer input err = %v", err)
	}
	osess.Close()
	sess.Close()
}

func TestDocumentAndModelArtifact(t *testing.T) {
	dir := t.TempDir()
	docPath := filepath.Join(dir, "report.html")
	if err := os.WriteFile(docPath, []byte("<h1>hello-doc</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	objPath := filepath.Join(dir, "tri.obj")
	if err := os.WriteFile(objPath, []byte("v 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, bridge, _ := startBridgeWithHost(t, []Adapter{
		&DocumentAdapter{AllowedRoots: []string{dir}}, &ModelAdapter{AllowedRoots: []string{dir}},
	})
	ctx := context.Background()
	docReq, _ := json.Marshal(map[string]any{"path": docPath})
	doc, err := mgr.Request(ctx, surfaces.Request{Kind: surfaces.KindDocument, Connector: "conn", Provider: "machine-b",
		Title: "文档", Run: 21, Request: docReq, CreatedBy: "connector"})
	if err != nil {
		t.Fatal(err)
	}
	if err := bridge.EnsureOpen(ctx, doc.ID); err != nil {
		t.Fatal(err)
	}
	datt, err := mgr.Attach(doc.ID, "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := bridge.Artifact(ctx, doc.ID, datt.Ticket, "/")
	if err != nil {
		t.Fatalf("artifact: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.Status != 200 || string(body) != "<h1>hello-doc</h1>" || !strings.Contains(resp.Headers.Get("Content-Type"), "text/html") {
		t.Fatalf("artifact response status=%d body=%q ct=%q", resp.Status, body, resp.Headers.Get("Content-Type"))
	}
	// Conversion command produces a PDF in SURFACE_OUTPUT_DIR.
	convPath := filepath.Join(dir, "deck.txt")
	_ = os.WriteFile(convPath, []byte("deck-source"), 0o600)
	convReq, _ := json.Marshal(map[string]any{
		"path": convPath, "format": "pdf",
		"command": []string{"/bin/sh", "-c", `printf 'converted-pdf-bytes' > "$SURFACE_OUTPUT_DIR/out.pdf"`},
	})
	conv, err := mgr.Request(ctx, surfaces.Request{Kind: surfaces.KindDocument, Connector: "conn", Provider: "machine-b",
		Title: "转换文档", Run: 22, Request: convReq, CreatedBy: "connector"})
	if err != nil {
		t.Fatal(err)
	}
	if err := bridge.EnsureOpen(ctx, conv.ID); err != nil {
		t.Fatal(err)
	}
	catt, err := mgr.Attach(conv.ID, "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	cresp, err := bridge.Artifact(ctx, conv.ID, catt.Ticket, "/")
	if err != nil {
		t.Fatal(err)
	}
	cbody, _ := io.ReadAll(cresp.Body)
	_ = cresp.Body.Close()
	if string(cbody) != "converted-pdf-bytes" || cresp.Headers.Get("Content-Type") != "application/pdf" {
		t.Fatalf("converted artifact body=%q ct=%q", cbody, cresp.Headers.Get("Content-Type"))
	}
	modelReq, _ := json.Marshal(map[string]any{"path": objPath})
	model, err := mgr.Request(ctx, surfaces.Request{Kind: surfaces.KindModel, Connector: "conn", Provider: "machine-b",
		Title: "模型", Run: 23, Request: modelReq, CreatedBy: "connector"})
	if err != nil {
		t.Fatal(err)
	}
	if err := bridge.EnsureOpen(ctx, model.ID); err != nil {
		t.Fatal(err)
	}
	matt, err := mgr.Attach(model.ID, "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	mresp, err := bridge.Artifact(ctx, model.ID, matt.Ticket, "/tri.obj")
	if err != nil {
		t.Fatal(err)
	}
	mbody, _ := io.ReadAll(mresp.Body)
	_ = mresp.Body.Close()
	if len(mbody) == 0 || !strings.Contains(string(mbody), "f 1 2 3") {
		t.Fatalf("model artifact body=%q", mbody)
	}
}

func TestWebSurfaceRawWebSocketUpgrade(t *testing.T) {
	// Backend WebSocket echo server using the raw HTTP upgrade (the Host
	// WebAdapter proxies bytes without understanding frames).
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			http.Error(w, "upgrade required", http.StatusBadRequest)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "no hijack", http.StatusInternalServerError)
			return
		}
		conn, rw, err := hj.Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nX-Echo: ok\r\n\r\n")
		_ = rw.Flush()
		buf := make([]byte, 4096)
		for {
			n, err := rw.Read(buf)
			if n > 0 {
				_, _ = conn.Write(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}))
	defer backend.Close()
	mgr, bridge, _ := startBridgeWithHost(t, []Adapter{&WebAdapter{Targets: map[string]string{"app": backend.URL}}})
	ctx := context.Background()
	req, _ := json.Marshal(map[string]any{"target": "app"})
	s, err := mgr.Request(ctx, surfaces.Request{Kind: surfaces.KindWeb, Connector: "conn", Provider: "machine-b",
		Title: "WS 页面", Run: 31, Request: req, CreatedBy: "connector"})
	if err != nil {
		t.Fatal(err)
	}
	if err := bridge.EnsureOpen(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	att, err := mgr.Attach(s.ID, "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := bridge.ProxyWS(ctx, s.ID, att.Ticket, ProxyRequest{Method: "GET", Path: "/ws",
		Headers: map[string][]string{
			"Upgrade": {"websocket"}, "Connection": {"Upgrade"},
			"Sec-WebSocket-Version": {"13"}, "Sec-WebSocket-Key": {"dGhlIHNhbXBsZSBub25jZQ=="},
		}})
	if err != nil {
		t.Fatalf("proxy ws: %v", err)
	}
	if resp.Status != 101 || resp.Headers.Get("X-Echo") != "ok" {
		t.Fatalf("status=%d headers=%v", resp.Status, resp.Headers)
	}
	if _, err := resp.Conn.Write([]byte("ping-ws")); err != nil {
		t.Fatal(err)
	}
	gotCh := make(chan string, 1)
	go func() {
		buf := make([]byte, 64)
		n, _ := resp.Conn.Read(buf)
		gotCh <- string(buf[:n])
	}()
	select {
	case got := <-gotCh:
		if got != "ping-ws" {
			t.Fatalf("ws echo = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ws echo")
	}
	_ = resp.Conn.Close()
}

func TestPullHostAutoStart(t *testing.T) {
	mgr, err := surfaces.NewManager(surfaces.MemoryStore{}, surfaces.DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	mgr.SetDeclarationLookup(testDeclarationLookup)
	bridge := NewBridge(mgr)
	host := NewHost(HostConfig{Connector: "conn", Provider: "machine-b",
		Adapters: []Adapter{&PTYAdapter{}}})
	started := 0
	bridge.SetPullStarter(func(_ context.Context, connector, provider string) (FrameConn, func(), error) {
		started++
		if connector != "conn" || provider != "machine-b" {
			t.Errorf("pull starter identity = %q/%q", connector, provider)
		}
		a, b := net.Pipe()
		ctx, cancel := context.WithCancel(context.Background())
		go func() { _ = host.Run(ctx, NewStdioFrameConn(b, b, b)) }()
		return NewStdioFrameConn(a, a, a), func() { cancel(); _ = a.Close(); _ = b.Close() }, nil
	})
	ctx := context.Background()
	req, _ := json.Marshal(map[string]any{"command": []string{"/bin/sh", "-c", "printf 'pull-ready\\n'; cat"}})
	s, err := mgr.Request(ctx, surfaces.Request{
		Kind: surfaces.KindTerminal, Connector: "conn", Provider: "machine-b", Title: "Pull 终端",
		Run: 41, Request: req, CreatedBy: "connector",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := bridge.EnsureOpen(ctx, s.ID); err != nil {
		t.Fatalf("ensure open via pull: %v", err)
	}
	if started != 1 {
		t.Fatalf("pull starters=%d want 1", started)
	}
	att, err := mgr.Attach(s.ID, "alice", "control")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := bridge.OpenTerminal(ctx, s.ID, att.Ticket, 80, 24)
	if err != nil {
		t.Fatalf("open terminal over pull: %v", err)
	}
	defer sess.Close()
	if err := sess.Write([]byte("pull-input\n")); err != nil {
		t.Fatal(err)
	}
	got := readUntil(t, sess, "pull-input", 5*time.Second)
	if !strings.Contains(got, "pull-ready") || !strings.Contains(got, "pull-input") {
		t.Fatalf("pull terminal output = %q", got)
	}
	// A second surface reuses the connected pull host without starting another process.
	s2, err := mgr.Request(ctx, surfaces.Request{
		Kind: surfaces.KindTerminal, Connector: "conn", Provider: "machine-b", Title: "Pull 终端 2",
		Run: 42, Request: req, CreatedBy: "connector",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := bridge.EnsureOpen(ctx, s2.ID); err != nil {
		t.Fatalf("second ensure open: %v", err)
	}
	if started != 1 {
		t.Fatalf("pull starters after reuse=%d want 1", started)
	}
}

var _ = time.Second
