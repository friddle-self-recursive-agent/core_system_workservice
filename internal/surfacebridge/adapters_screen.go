package surfacebridge

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfaces"
)

// ScreenAdapter turns a periodic image capture command and an optional input
// command into a framed screen surface. The command prints one PNG/JPEG image
// to stdout per invocation; input events are written as JSON lines to the input
// command's stdin.
type ScreenAdapter struct {
	AllowedCommands []string
	MaxFrameBytes   int
}

func (a *ScreenAdapter) Info() AdapterInfo {
	return AdapterInfo{
		Kind: surfaces.KindScreen, Adapter: "frames", Profiles: []string{"frames"},
		Capabilities: surfaces.DefaultCapabilities(surfaces.KindScreen),
	}
}

type screenOpenRequest struct {
	Capture    any `json:"capture"`
	Input      any `json:"input,omitempty"`
	IntervalMs int `json:"intervalMs,omitempty"`
}

func (a *ScreenAdapter) Open(ctx context.Context, _ string, raw json.RawMessage) (HostSurface, error) {
	var req screenOpenRequest
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("screen 请求不可解析: %w", err)
		}
	}
	capture, err := commandArgv(req.Capture)
	if err != nil || len(capture) == 0 {
		return nil, errors.New("screen surface 需要 capture 命令")
	}
	if err := a.checkCommand(capture); err != nil {
		return nil, err
	}
	var input []string
	if req.Input != nil {
		input, err = commandArgv(req.Input)
		if err != nil {
			return nil, err
		}
		if len(input) > 0 {
			if err := a.checkCommand(input); err != nil {
				return nil, err
			}
		}
	}
	interval := time.Duration(req.IntervalMs) * time.Millisecond
	if interval < 100*time.Millisecond {
		interval = 500 * time.Millisecond
	}
	if interval > 30*time.Second {
		interval = 30 * time.Second
	}
	maxFrame := a.MaxFrameBytes
	if maxFrame <= 0 {
		maxFrame = 8 << 20
	}
	s := &screenSurface{capture: capture, input: input, interval: interval, maxFrame: maxFrame, ctx: ctx}
	if len(input) > 0 {
		if err := s.startInput(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (a *ScreenAdapter) checkCommand(argv []string) error {
	if len(a.AllowedCommands) == 0 {
		return nil
	}
	for _, allowed := range a.AllowedCommands {
		if argv[0] == allowed {
			return nil
		}
	}
	return fmt.Errorf("命令 %q 不在宿主允许列表", argv[0])
}

func commandArgv(raw any) ([]string, error) {
	switch v := raw.(type) {
	case nil:
		return nil, nil
	case string:
		if strings.TrimSpace(v) == "" {
			return nil, nil
		}
		return []string{"/bin/sh", "-c", v}, nil
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if !ok || strings.ContainsRune(s, 0) {
				return nil, errors.New("命令参数必须是字符串数组")
			}
			out = append(out, s)
		}
		return out, nil
	case []string:
		return append([]string(nil), v...), nil
	default:
		return nil, errors.New("命令必须是字符串或字符串数组")
	}
}

type screenSurface struct {
	capture  []string
	input    []string
	interval time.Duration
	maxFrame int
	ctx      context.Context

	mu      sync.Mutex
	inputIn io.WriteCloser
	closed  bool
	done    chan struct{}
	once    sync.Once
}

func (s *screenSurface) Meta() map[string]any {
	return map[string]any{"format": "frames", "intervalMs": int(s.interval / time.Millisecond)}
}
func (s *screenSurface) Capabilities() []string {
	return surfaces.DefaultCapabilities(surfaces.KindScreen)
}
func (s *screenSurface) Read([]byte) (int, error) { return 0, io.EOF }
func (s *screenSurface) Write([]byte) (int, error) {
	return 0, errUnsupportedProfile
}
func (s *screenSurface) Resize(int, int) error { return nil }
func (s *screenSurface) HTTP(context.Context, HTTPRequest, io.Reader) (HTTPResponse, error) {
	return HTTPResponse{}, errUnsupportedProfile
}
func (s *screenSurface) WS(context.Context, HTTPRequest) (WSUpgrade, error) {
	return WSUpgrade{}, errUnsupportedProfile
}
func (s *screenSurface) Artifact(string) (io.ReadCloser, string, int64, error) {
	return nil, "", 0, errUnsupportedProfile
}

func (s *screenSurface) startInput() error {
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, s.input[0], s.input[1:]...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动输入注入命令失败: %w", err)
	}
	s.inputIn = stdin
	go func() { _ = cmd.Wait() }()
	return nil
}

func (s *screenSurface) NextFrame(ctx context.Context) ([]byte, error) {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return nil, io.EOF
	}
	timer := time.NewTimer(s.interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.done:
		return nil, io.EOF
	case <-timer.C:
	}
	frame, err := s.captureFrame(ctx)
	if err != nil {
		return nil, err
	}
	return frame, nil
}

func (s *screenSurface) captureFrame(ctx context.Context) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, s.capture[0], s.capture[1:]...)
	var out limitedBuffer
	out.limit = s.maxFrame
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("screen 捕获失败: %w", err)
	}
	raw := out.buf.Bytes()
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("screen 帧不是有效 PNG/JPEG: %w", err)
	}
	var codec byte
	switch format {
	case "png":
		codec = 1
	case "jpeg":
		codec = 2
	default:
		return nil, fmt.Errorf("不支持的屏幕帧格式 %q", format)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 100000 || cfg.Height > 100000 {
		return nil, errors.New("屏幕帧尺寸非法")
	}
	frame := make([]byte, 9+len(raw))
	frame[0] = codec
	binary.BigEndian.PutUint32(frame[1:5], uint32(cfg.Width))
	binary.BigEndian.PutUint32(frame[5:9], uint32(cfg.Height))
	copy(frame[9:], raw)
	return frame, nil
}

func (s *screenSurface) Input(events []InputEvent) error {
	if len(events) == 0 {
		return nil
	}
	s.mu.Lock()
	w := s.inputIn
	closed := s.closed
	s.mu.Unlock()
	if w == nil || closed {
		return nil
	}
	for _, ev := range events {
		raw, err := json.Marshal(ev)
		if err != nil {
			continue
		}
		raw = append(raw, '\n')
		if _, err := w.Write(raw); err != nil {
			return nil
		}
	}
	return nil
}

func (s *screenSurface) Close() error {
	s.once.Do(func() {
		s.mu.Lock()
		s.closed = true
		w := s.inputIn
		s.inputIn = nil
		if s.done == nil {
			s.done = make(chan struct{})
		}
		close(s.done)
		s.mu.Unlock()
		if w != nil {
			_ = w.Close()
		}
	})
	return nil
}

// limitedBuffer bounds capture output without allocating beyond limit.
type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.limit > 0 && b.buf.Len()+len(p) > b.limit {
		return 0, errors.New("捕获输出超过上限")
	}
	return b.buf.Write(p)
}
