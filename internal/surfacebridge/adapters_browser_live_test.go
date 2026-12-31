package surfacebridge

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"testing"
	"time"
)

// TestBrowserAdapterLive 实机冒烟（缺 CORE_SYSTEM_CHROME 即跳过）：真起 driverless
// Chrome → 导航本地静态页 → NextFrame 应在数秒内吐出首帧；输入注入应无错误返回。
func TestBrowserAdapterLive(t *testing.T) {
	if os.Getenv("CORE_SYSTEM_CHROME") == "" {
		t.Skip("CORE_SYSTEM_CHROME 未设置，跳过实机冒烟")
	}
	// 先验 URL 校验面：about:blank/file:// 都该被拒。
	a := &BrowserAdapter{MaxBrowsers: 1}
	if _, err := a.Open(context.Background(), "srf_live", json.RawMessage(`{"url":"about:blank"}`)); err == nil {
		t.Fatal("about:blank 应被 URL 校验拒绝")
	}

	// 本机 http 页面（CDP 连 127.0.0.1 不出网）。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><head><title>live smoke</title></head><body style='font-size:40px'>" +
			"<h1 id='t'>页面坞冒烟</h1><form action='#'><input id='u' type='text'><input id='p' type='password'>" +
			"<button id='go'>登录</button></form></body></html>"))
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	pageURL := "http://" + ln.Addr().String() + "/"

	ctx := context.Background()
	s, err := a.Open(ctx, "srf_live", json.RawMessage(`{"url":"`+pageURL+`","width":800,"height":600}`))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	defer s.Close()

	fctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	frame, err := s.NextFrame(fctx)
	if err != nil {
		t.Fatalf("首帧失败: %v", err)
	}
	if len(frame) <= 9 {
		t.Fatalf("首帧过小: %d", len(frame))
	}
	w := binary.BigEndian.Uint32(frame[1:5])
	h := binary.BigEndian.Uint32(frame[5:9])
	t.Logf("首帧 codec=%d %dx%d bytes=%d", frame[0], w, h, len(frame))
	if w == 0 || h == 0 {
		t.Fatal("帧尺寸非法")
	}

	// 第二帧（心跳/损伤任一路径）也应可达。
	if _, err := s.NextFrame(fctx); err != nil {
		t.Fatalf("第二帧失败: %v", err)
	}

	// 输入注入：pointer 点击 + 具名键 + 文本，全部应无错误返回。
	if err := s.Input([]InputEvent{
		{Type: "pointer", Action: "down", X: 100, Y: 100, Button: 0, Buttons: 1},
		{Type: "pointer", Action: "up", X: 100, Y: 100, Button: 0},
		{Type: "key", Action: "down", Code: "Enter", Key: "Enter"},
		{Type: "key", Action: "up", Code: "Enter", Key: "Enter"},
		{Type: "text", Text: "hi"},
	}); err != nil {
		t.Fatalf("输入注入失败: %v", err)
	}
}
