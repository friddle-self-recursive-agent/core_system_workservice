package surfacebridge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBrowserAdapterLoginLive(t *testing.T) {
	if os.Getenv("CORE_SYSTEM_CHROME") == "" {
		t.Skip("CORE_SYSTEM_CHROME 未设置，跳过实机冒烟")
	}
	var posts int32
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if u, e := r.Cookie("smoke_user"); e == nil && u.Value != "" {
			_, _ = w.Write([]byte("<html><head><title>welcome</title></head><body><h1 id='w'>Welcome " + url.QueryEscape(u.Value) + "</h1></body></html>"))
			return
		}
		_, _ = w.Write([]byte("<html><head><title>login</title></head><body><form method='POST' action='/login'>" +
			"<input name='username' type='text'><input name='password' type='password'><button type='submit'>登录</button></form></body></html>"))
	})
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			atomic.AddInt32(&posts, 1)
			_ = r.ParseForm()
			http.SetCookie(w, &http.Cookie{Name: "smoke_user", Value: r.Form.Get("username"), Path: "/"})
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		http.Redirect(w, r, "/", http.StatusFound)
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	pageURL := "http://" + ln.Addr().String() + "/"

	a := &BrowserAdapter{MaxBrowsers: 1}
	ctx := context.Background()
	s, err := a.Open(ctx, "srf_login", json.RawMessage(`{"url":"`+pageURL+`","width":900,"height":700}`))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()
	time.Sleep(500 * time.Millisecond) // 首帧出画

	payload, _ := json.Marshal(map[string]any{"username": "demo", "password": "pw123", "submit": true})
	if err := s.Input([]InputEvent{{Type: "command", Code: "login", Text: base64.StdEncoding.EncodeToString(payload)}}); err != nil {
		t.Fatalf("login 命令返回错误: %v", err) // Input 错误会在这里显式暴露
	}
	// 等提交导航落地
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		if atomic.LoadInt32(&posts) > 0 {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Logf("POST /login hits = %d", atomic.LoadInt32(&posts))
	// 页面真值：同包下取出 browserSurface 的 browser 直读
	bs, ok := s.(*browserSurface)
	if !ok {
		t.Fatalf("Open 应返回 *browserSurface，实得 %T", s)
	}
	var out struct {
		Title string `json:"title"`
		H1    string `json:"h1"`
	}
	ge := bs.browser.EvalJSON(ctx, `({title: document.title, h1: (document.querySelector('h1')||{}).textContent || ''})`, &out)
	t.Logf("page: err=%v title=%q h1=%q", ge, out.Title, out.H1)
	if out.H1 == "" {
		if png, err := bs.browser.Screenshot(ctx, 900, 700, false); err == nil {
			_ = os.MkdirAll("/tmp/browser-smoke/shots", 0o755)
			_ = os.WriteFile(filepath.Join("/tmp/browser-smoke/shots", "login-after.png"), png, 0o644)
			t.Log("已存截图 /tmp/browser-smoke/shots/login-after.png")
		}
	}
	if atomic.LoadInt32(&posts) == 0 {
		t.Fatal("登录提交未发生（POST /login 零命中）")
	}
	if !strings.HasPrefix(out.H1, "Welcome") {
		t.Fatalf("应见欢迎页，实得 h1=%q", out.H1)
	}
}

