package surfacebridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/creack/pty"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfaces"
)

// HTTPRequest is one proxied HTTP request addressed to a web surface target.
type HTTPRequest struct {
	Method  string
	Path    string
	Headers http.Header
}

// HTTPResponse is the target's HTTP response; Body is streamed over SBP DATA.
type HTTPResponse struct {
	Status  int
	Headers http.Header
	Body    io.ReadCloser
}

// WSUpgrade is the raw result of a WebSocket upgrade against a local target.
// Status 101 means Conn carries the raw WebSocket byte stream after headers.
type WSUpgrade struct {
	Status  int
	Headers http.Header
	Conn    io.ReadWriteCloser
}

// HostSurface is the adapter-side runtime object of one opened surface.
type HostSurface interface {
	Meta() map[string]any
	Capabilities() []string
	Read(p []byte) (int, error) // pty output (io.EOF = ended)
	Write(p []byte) (int, error)
	Resize(cols, rows int) error
	HTTP(ctx context.Context, req HTTPRequest, body io.Reader) (HTTPResponse, error)
	// WS establishes a raw WebSocket tunnel to the surface's local target.
	WS(ctx context.Context, req HTTPRequest) (WSUpgrade, error)
	// NextFrame returns one framed screen frame (codec/width/height + bytes).
	NextFrame(ctx context.Context) ([]byte, error)
	// Input injects semantic input events (screen surfaces).
	Input(events []InputEvent) error
	// Artifact streams a document/model artifact by logical path.
	Artifact(path string) (io.ReadCloser, string, int64, error)
	Close() error
}

// Adapter opens runtime surfaces on behalf of a Host Bridge.
type Adapter interface {
	Info() AdapterInfo
	Open(ctx context.Context, surfaceID string, request json.RawMessage) (HostSurface, error)
}

var errUnsupportedProfile = errors.New("profile unsupported by adapter")

// PTYAdapter runs a local process under a pseudo-terminal.
type PTYAdapter struct {
	DefaultCommand  []string
	AllowedCommands []string
	Env             []string
	Cwd             string
}

func (a *PTYAdapter) Info() AdapterInfo {
	return AdapterInfo{
		Kind: surfaces.KindTerminal, Adapter: "pty", Profiles: []string{"pty"},
		Capabilities: surfaces.DefaultCapabilities(surfaces.KindTerminal), Persistent: true,
	}
}

type ptyOpenRequest struct {
	Command any               `json:"command,omitempty"`
	Cwd     string            `json:"cwd,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Cols    int               `json:"cols,omitempty"`
	Rows    int               `json:"rows,omitempty"`
}

func decodeCommand(raw any) ([]string, error) {
	switch v := raw.(type) {
	case nil:
		return nil, nil
	case string:
		if strings.TrimSpace(v) == "" {
			return nil, nil
		}
		return []string{"/bin/sh", "-c", v}, nil
	case []any:
		var out []string
		for _, item := range v {
			s, ok := item.(string)
			if !ok || strings.ContainsRune(s, 0) {
				return nil, errors.New("command 参数必须是非空字符串")
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, errors.New("command 必须是字符串或字符串数组")
	}
}

func (a *PTYAdapter) Open(ctx context.Context, surfaceID string, raw json.RawMessage) (HostSurface, error) {
	var req ptyOpenRequest
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("PTY 请求不可解析: %w", err)
		}
	}
	argv, err := decodeCommand(req.Command)
	if err != nil {
		return nil, err
	}
	if len(argv) == 0 {
		argv = append([]string(nil), a.DefaultCommand...)
	}
	if len(argv) == 0 {
		argv = []string{"/bin/sh"}
	}
	if len(a.AllowedCommands) > 0 {
		ok := false
		for _, allowed := range a.AllowedCommands {
			if argv[0] == allowed {
				ok = true
				break
			}
		}
		if !ok {
			return nil, fmt.Errorf("命令 %q 不在宿主允许列表", argv[0])
		}
	}
	cols, rows := req.Cols, req.Rows
	if cols <= 0 || cols > 500 {
		cols = 120
	}
	if rows <= 0 || rows > 200 {
		rows = 32
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	if req.Cwd != "" {
		cmd.Dir = req.Cwd
	} else if a.Cwd != "" {
		cmd.Dir = a.Cwd
	}
	env := append([]string(nil), os.Environ()...)
	env = append(env, "TERM=xterm-256color")
	env = append(env, a.Env...)
	for k, v := range req.Env {
		if strings.ContainsAny(k, "=\x00") || strings.ContainsRune(v, 0) {
			return nil, errors.New("env 含非法字符")
		}
		env = append(env, k+"="+v)
	}
	cmd.Env = env
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
	if err != nil {
		return nil, fmt.Errorf("启动终端失败: %w", err)
	}
	s := &ptySurface{ptmx: ptmx, cmd: cmd, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(s.done)
	}()
	return s, nil
}

type ptySurface struct {
	mu     sync.Mutex
	ptmx   *os.File
	cmd    *exec.Cmd
	done   chan struct{}
	closed bool
	meta   map[string]any
}

func (s *ptySurface) Meta() map[string]any { return map[string]any{"terminal": "pty"} }
func (s *ptySurface) Capabilities() []string {
	return surfaces.DefaultCapabilities(surfaces.KindTerminal)
}

func (s *ptySurface) Read(p []byte) (int, error) {
	n, err := s.ptmx.Read(p)
	if err != nil {
		select {
		case <-s.done:
			return n, io.EOF
		default:
		}
	}
	return n, err
}

func (s *ptySurface) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	return s.ptmx.Write(p)
}

func (s *ptySurface) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return io.ErrClosedPipe
	}
	return pty.Setsize(s.ptmx, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
}

func (s *ptySurface) HTTP(context.Context, HTTPRequest, io.Reader) (HTTPResponse, error) {
	return HTTPResponse{}, errUnsupportedProfile
}
func (s *ptySurface) WS(context.Context, HTTPRequest) (WSUpgrade, error) {
	return WSUpgrade{}, errUnsupportedProfile
}
func (s *ptySurface) NextFrame(context.Context) ([]byte, error) {
	return nil, errUnsupportedProfile
}
func (s *ptySurface) Input([]InputEvent) error { return errUnsupportedProfile }
func (s *ptySurface) Artifact(string) (io.ReadCloser, string, int64, error) {
	return nil, "", 0, errUnsupportedProfile
}

func (s *ptySurface) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	ptmx := s.ptmx
	cmd := s.cmd
	s.mu.Unlock()
	if ptmx != nil {
		_ = ptmx.Close()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
	}
	return nil
}

// WebAdapter proxies HTTP requests to a declared local target. Targets must be
// loopback HTTP(S) endpoints (or selected by name from Targets).
type WebAdapter struct {
	Targets map[string]string
	Client  *http.Client
}

func (a *WebAdapter) Info() AdapterInfo {
	return AdapterInfo{
		Kind: surfaces.KindWeb, Adapter: "http-proxy", Profiles: []string{"http"},
		Capabilities: surfaces.DefaultCapabilities(surfaces.KindWeb), Targets: []string{"loopback"},
	}
}

type webOpenRequest struct {
	Target string `json:"target,omitempty"`
	URL    string `json:"url,omitempty"`
}

func (a *WebAdapter) Open(_ context.Context, _ string, raw json.RawMessage) (HostSurface, error) {
	var req webOpenRequest
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("web 请求不可解析: %w", err)
		}
	}
	key := strings.TrimSpace(req.Target)
	if key == "" {
		key = strings.TrimSpace(req.URL)
	}
	if key == "" {
		return nil, errors.New("web surface 需要 target")
	}
	target := ""
	if a.Targets != nil {
		target = strings.TrimSpace(a.Targets[key])
	}
	if target == "" {
		target = key
	}
	u, err := url.Parse(target)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("web surface target 必须是 http(s) URL 或在宿主 Targets 声明")
	}
	host := strings.ToLower(u.Hostname())
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return nil, fmt.Errorf("web surface 目标 %q 不是回环地址", host)
	}
	return &webSurface{base: u, client: a.Client}, nil
}

type webSurface struct {
	base   *url.URL
	client *http.Client
}

func (s *webSurface) Meta() map[string]any     { return map[string]any{} }
func (s *webSurface) Capabilities() []string   { return surfaces.DefaultCapabilities(surfaces.KindWeb) }
func (s *webSurface) Read([]byte) (int, error) { return 0, io.EOF }
func (s *webSurface) Write([]byte) (int, error) {
	return 0, errUnsupportedProfile
}
func (s *webSurface) Resize(int, int) error { return nil }
func (s *webSurface) Close() error          { return nil }
func (s *webSurface) NextFrame(context.Context) ([]byte, error) {
	return nil, errUnsupportedProfile
}
func (s *webSurface) Input([]InputEvent) error { return errUnsupportedProfile }
func (s *webSurface) Artifact(string) (io.ReadCloser, string, int64, error) {
	return nil, "", 0, errUnsupportedProfile
}

func (s *webSurface) HTTP(ctx context.Context, req HTTPRequest, body io.Reader) (HTTPResponse, error) {
	ref, err := url.Parse(req.Path)
	if err != nil {
		return HTTPResponse{}, fmt.Errorf("path 不可解析: %w", err)
	}
	u := *s.base
	u.Path = joinURLPath(s.base.Path, ref.Path)
	u.RawQuery = ref.RawQuery
	method := req.Method
	if method == "" {
		method = http.MethodGet
	}
	out, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return HTTPResponse{}, err
	}
	for k, vs := range req.Headers {
		if strings.EqualFold(k, "Host") || strings.EqualFold(k, "Accept-Encoding") || isHopHeader(k) {
			continue
		}
		for _, v := range vs {
			out.Header.Add(k, v)
		}
	}
	if out.Header.Get("User-Agent") == "" {
		out.Header.Set("User-Agent", "cored-surface-bridge/1")
	}
	client := s.client
	if client == nil {
		dialer := &net.Dialer{Timeout: 10 * time.Second}
		client = &http.Client{Transport: &http.Transport{
			Proxy: nil,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if err := enforceLoopbackAddr(addr); err != nil {
					return nil, err
				}
				return dialer.DialContext(ctx, network, addr)
			},
		}}
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	resp, err := client.Do(out)
	if err != nil {
		return HTTPResponse{}, err
	}
	return HTTPResponse{Status: resp.StatusCode, Headers: resp.Header.Clone(), Body: resp.Body}, nil
}

func joinURLPath(base, ref string) string {
	if strings.TrimSuffix(base, "/") == "" {
		if !strings.HasPrefix(ref, "/") {
			return "/" + ref
		}
		return ref
	}
	return strings.TrimSuffix(base, "/") + "/" + strings.TrimPrefix(ref, "/")
}

func enforceLoopbackAddr(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("目标地址 %q 不是回环地址", host)
}

func isHopHeader(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "connection", "keep-alive", "proxy-authenticate", "proxy-authorization",
		"te", "trailer", "transfer-encoding", "upgrade", "proxy-connection":
		return true
	}
	return false
}

// IsHopHeader is exported for the HTTP proxy route's header filtering.
func IsHopHeader(key string) bool { return isHopHeader(key) }
