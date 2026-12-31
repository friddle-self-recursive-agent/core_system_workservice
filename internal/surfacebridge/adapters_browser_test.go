package surfacebridge

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"
)

func TestNormalizePageURL(t *testing.T) {
	ok := []string{
		"https://demo.dev.loreshort.com/cms/",
		"http://10.10.32.229:8080/login",
		"  https://Example.COM/Path?x=1#frag  ",
	}
	for _, in := range ok {
		if _, err := normalizePageURL(in); err != nil {
			t.Fatalf("normalizePageURL(%q) 不应拒绝: %v", in, err)
		}
	}
	bad := []string{
		"", "   ",
		"file:///etc/passwd",
		"chrome://settings",
		"chrome-extension://abc/main.js",
		"javascript:alert(1)",
		"ftp://example.com/x",
		"/relative/path",
		"https://", // 无 host
	}
	for _, in := range bad {
		if _, err := normalizePageURL(in); err == nil {
			t.Fatalf("normalizePageURL(%q) 应拒绝", in)
		}
	}
	got, err := normalizePageURL("HTTPS://EXAMPLE.COM:443/a")
	if err != nil {
		t.Fatalf("大小写 scheme/host 应放行: %v", err)
	}
	if !strings.HasPrefix(got, "https://example.com") {
		t.Fatalf("规整后应保留 scheme/host: %q", got)
	}
}

func TestClampViewport(t *testing.T) {
	if w, h := clampViewport(0, 0); w != 1280 || h != 800 {
		t.Fatalf("缺省应为 1280x800，实得 %dx%d", w, h)
	}
	if w, h := clampViewport(100, 5000); w != 400 || h != 2160 {
		t.Fatalf("应钳到边界，实得 %dx%d", w, h)
	}
	if w, h := clampViewport(1920, 1080); w != 1920 || h != 1080 {
		t.Fatalf("合理值应原样通过，实得 %dx%d", w, h)
	}
}

func TestWrapFrame(t *testing.T) {
	img := []byte{1, 2, 3, 4}
	frame := wrapFrame(2, 1280, 800, img)
	if len(frame) != 9+len(img) {
		t.Fatalf("帧长应为 9+%d，实得 %d", len(img), len(frame))
	}
	if frame[0] != 2 {
		t.Fatalf("codec 应为 2（jpeg），实得 %d", frame[0])
	}
	if w := binary.BigEndian.Uint32(frame[1:5]); w != 1280 {
		t.Fatalf("width 应为 1280，实得 %d", w)
	}
	if h := binary.BigEndian.Uint32(frame[5:9]); h != 800 {
		t.Fatalf("height 应为 800，实得 %d", h)
	}
	if !bytes.Equal(frame[9:], img) {
		t.Fatal("图像字节应原样拷贝")
	}
}

func TestDecodeCommandPayload(t *testing.T) {
	raw, err := json.Marshal(map[string]any{"username": "管理员", "password": "p@ss"})
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.StdEncoding.EncodeToString(raw)
	got, err := decodeCommandPayload(b64)
	if err != nil {
		t.Fatalf("合法载荷不应报错: %v", err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatal("载荷应原样还原")
	}
	if _, err := decodeCommandPayload(""); err == nil {
		t.Fatal("空载荷应拒绝")
	}
	if _, err := decodeCommandPayload("!!!not-base64!!!"); err == nil {
		t.Fatal("非法 base64 应拒绝")
	}
	if _, err := decodeCommandPayload(base64.StdEncoding.EncodeToString(make([]byte, 17<<10))); err == nil {
		t.Fatal("超限载荷应拒绝")
	}
}

func TestBrowserOpenRequestParsing(t *testing.T) {
	var req browserOpenRequest
	raw := json.RawMessage(`{"url":"https://demo.example.com/","width":900,"height":600,"cdpEndpoint":"ws://127.0.0.1:9222/devtools/browser/x"}`)
	if err := json.Unmarshal(raw, &req); err != nil {
		t.Fatalf("请求解析失败: %v", err)
	}
	if req.URL != "https://demo.example.com/" || req.Width != 900 || req.Height != 600 {
		t.Fatalf("字段映射不符: %+v", req)
	}
	if !strings.HasPrefix(req.CdpEndpoint, "ws://") {
		t.Fatalf("cdpEndpoint 应原样保留: %q", req.CdpEndpoint)
	}
}

func TestMouseButtonName(t *testing.T) {
	cases := map[int]string{0: "left", 1: "middle", 2: "right", 7: "left"}
	for in, want := range cases {
		if got := mouseButtonName(in); got != want {
			t.Fatalf("mouseButtonName(%d)=%q，应 %q", in, got, want)
		}
	}
}
