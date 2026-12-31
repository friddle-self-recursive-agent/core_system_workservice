// cdp_screencast.go —— browser surface 需要的 CDP 连续画面与注入输入。
//
// 与 page-audit 的一次性截图不同，页面坞要的是「活页面」：Page.startScreencast 订阅
// 损伤帧（内容没变 chrome 不发帧，所以 NextFrame 侧要有心跳兜底），输入用
// Input.dispatchMouseEvent / dispatchKeyEvent / insertText 注入。事件订阅全部经
// cdpConn.Subscribe，处理器只做「解码入缓冲+发通知」，ack 丢独立 goroutine，
// 绝不在 readLoop 里同步回 CDP 命令（会饿死响应分发）。
package pageaudit

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Attach 连接外部 CDP 端点并开一个自己的 page target（不拥有进程）。
// endpoint 是浏览器级 WebSocket URL（实例可把它指向 chrome-driverless 服务的
// /devtools WS 桥，复用其常驻 profile 登录态）；Close 只关 target，不杀浏览器。
func Attach(ctx context.Context, endpoint string, o LaunchOptions) (*Browser, error) {
	if strings.TrimSpace(endpoint) == "" {
		return nil, fmt.Errorf("CDP 端点为空")
	}
	conn, err := dialCDP(ctx, endpoint)
	if err != nil {
		return nil, fmt.Errorf("CDP 端点连接失败（%s）: %w", endpoint, err)
	}
	b := &Browser{conn: conn, minNodes: o.MinNodes}
	var created struct {
		TargetID string `json:"targetId"`
	}
	if err := conn.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, &created); err != nil {
		conn.close()
		return nil, fmt.Errorf("CDP createTarget 失败: %w", err)
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err := conn.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": created.TargetID, "flatten": true}, &attached); err != nil {
		_ = conn.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": created.TargetID}, nil)
		conn.close()
		return nil, fmt.Errorf("CDP attachToTarget 失败: %w", err)
	}
	b.session = attached.SessionID
	b.targetID = created.TargetID
	if o.Width > 0 && o.Height > 0 {
		if err := b.setViewport(ctx, o.Width, o.Height); err != nil {
			b.Close()
			return nil, err
		}
	}
	_ = b.conn.call(ctx, b.session, "Page.enable", map[string]any{}, nil)
	return b, nil
}

// NavigateRaw 只发导航不等渲染就绪（页面坞的地址栏行为：画面自己会跟上）。
func (b *Browser) NavigateRaw(ctx context.Context, url string) error {
	return b.conn.call(ctx, b.session, "Page.navigate", map[string]any{"url": url}, nil)
}

// Subscribe 暴露 CDP 事件订阅（browser surface 用 Page.frameNavigated 感知页面自发
// 导航——登录提交/点链接都不经过调用方，画面续命只能靠事件）。处理器须非阻塞。
func (b *Browser) Subscribe(method string, fn func(json.RawMessage)) (cancel func()) {
	return b.conn.Subscribe(method, fn)
}

// StopScreencast 显式停订阅（restart 时序兜底：chrome 对重复 start 报
// 「Screencast is already active」，先 stop 再 start 才稳）。
func (b *Browser) StopScreencast(ctx context.Context) error {
	return b.conn.call(ctx, b.session, "Page.stopScreencast", map[string]any{}, nil)
}

// Reload 刷新当前页。
func (b *Browser) Reload(ctx context.Context) error {
	return b.conn.call(ctx, b.session, "Page.reload", map[string]any{}, nil)
}

// ---- 注入输入 ----

// MouseAction 一次鼠标动作（CDP Input.dispatchMouseEvent 的受控投影）。
type MouseAction struct {
	Type       string // mousePressed / mouseReleased / mouseMoved / mouseWheel
	X, Y       float64
	Button     string  // left / middle / right（mouseWheel 忽略）
	Buttons    int     // 按位掩码（按住拖动时带上）
	ClickCount int     // down/up 配对计数
	DeltaX     float64 // mouseWheel 用
	DeltaY     float64
	Modifiers  int
}

// DispatchMouse 注入鼠标动作。
func (b *Browser) DispatchMouse(ctx context.Context, a MouseAction) error {
	params := map[string]any{"type": a.Type, "x": a.X, "y": a.Y, "button": a.Button, "buttons": a.Buttons}
	if a.ClickCount > 0 {
		params["clickCount"] = a.ClickCount
	}
	if a.Modifiers > 0 {
		params["modifiers"] = a.Modifiers
	}
	if a.Type == "mouseWheel" {
		params["deltaX"] = a.DeltaX
		params["deltaY"] = a.DeltaY
	}
	return b.conn.call(ctx, b.session, "Input.dispatchMouseEvent", params, nil)
}

// KeyAction 一次键盘动作（CDP Input.dispatchKeyEvent 的受控投影）。
type KeyAction struct {
	Type                  string // rawKeyDown / char / keyUp
	Code                  string // 物理键名（KeyA / Enter / Digit1…）
	Key                   string // 键值（a / Enter / 1…）
	Text                  string // char 型带文本；Enter 用 "\r"
	WindowsVirtualKeyCode int
	Modifiers             int
}

// DispatchKey 注入键盘动作。WindowsVirtualKeyCode<=0 时按 Code 推导。
func (b *Browser) DispatchKey(ctx context.Context, a KeyAction) error {
	params := map[string]any{"type": a.Type}
	if a.Code != "" {
		params["code"] = a.Code
	}
	if a.Key != "" {
		params["key"] = a.Key
	}
	vk := a.WindowsVirtualKeyCode
	if vk <= 0 {
		vk = VirtualKeyCode(a.Code)
	}
	if vk > 0 {
		params["windowsVirtualKeyCode"] = vk
	}
	if a.Text != "" {
		params["text"] = a.Text
		params["unmodifiedText"] = strings.ToLower(a.Text)
	}
	if a.Modifiers > 0 {
		params["modifiers"] = a.Modifiers
	}
	return b.conn.call(ctx, b.session, "Input.dispatchKeyEvent", params, nil)
}

// InsertText 注入文本（等价粘贴：不走逐键事件，中文/表情都稳）。
func (b *Browser) InsertText(ctx context.Context, text string) error {
	return b.conn.call(ctx, b.session, "Input.insertText", map[string]any{"text": text}, nil)
}

// ModifiersBitmask 前端 modifiers 名 → CDP 位掩码（Alt=1 Ctrl=2 Meta=4 Shift=8）。
func ModifiersBitmask(mods []string) int {
	mask := 0
	for _, m := range mods {
		switch strings.ToLower(strings.TrimSpace(m)) {
		case "alt":
			mask |= 1
		case "control", "ctrl":
			mask |= 2
		case "meta", "command":
			mask |= 4
		case "shift":
			mask |= 8
		}
	}
	return mask
}

// VirtualKeyCode 由 code 推 Windows 虚拟键码（推不出=0，CDP 允许缺省）。
func VirtualKeyCode(code string) int {
	special := map[string]int{
		"Enter": 13, "Tab": 9, "Backspace": 8, "Delete": 46, "Escape": 27, "Space": 32,
		"ArrowLeft": 37, "ArrowUp": 38, "ArrowRight": 39, "ArrowDown": 40,
		"Home": 36, "End": 35, "PageUp": 33, "PageDown": 34, "Insert": 45,
		"Minus": 189, "Equal": 187, "Backquote": 192, "Comma": 188, "Period": 190,
		"Slash": 191, "Semicolon": 186, "Quote": 222, "BracketLeft": 219,
		"BracketRight": 221, "Backslash": 220, "NumpadEnter": 13, "NumpadAdd": 107,
		"NumpadSubtract": 109, "NumpadDecimal": 110,
	}
	if v, ok := special[code]; ok {
		return v
	}
	if strings.HasPrefix(code, "Key") && len(code) == 4 {
		c := code[3]
		if c >= 'A' && c <= 'Z' {
			return int(c) // 'A'..'Z' 的 ASCII 就是 VK_A..VK_Z
		}
	}
	if strings.HasPrefix(code, "Digit") && len(code) == 6 {
		c := code[5]
		if c >= '0' && c <= '9' {
			return int(c) // '0'..'9' 的 ASCII 就是 VK_0..VK_9
		}
	}
	if strings.HasPrefix(code, "Numpad") && len(code) == 7 {
		c := code[6]
		if c >= '0' && c <= '9' {
			return 96 + int(c-'0') // VK_NUMPAD0=96
		}
	}
	if strings.HasPrefix(code, "F") {
		n := 0
		for _, r := range code[1:] {
			if r < '0' || r > '9' {
				return 0
			}
			n = n*10 + int(r-'0')
		}
		if n >= 1 && n <= 24 {
			return 111 + n // VK_F1=112
		}
	}
	return 0
}

// ---- 连续画面 ----

// ScreencastOptions startScreencast 参数（缺省 jpeg q60，视口上限 1600×1200）。
type ScreencastOptions struct {
	Quality   int
	MaxWidth  int
	MaxHeight int
}

// Screencast 一路 Page.startScreencast 订阅：最新帧缓冲 + 等新帧 + 独立 ack。
type Screencast struct {
	b        *Browser
	cancel   func()
	mu       sync.Mutex
	seq      uint64
	data     []byte
	width    int
	height   int
	notify   chan struct{}
	stop     chan struct{}
	stopOnce sync.Once
	acks     chan string
}

// StartScreencast 开启损伤帧订阅。Page.enable 由 Launch/Attach 保证已调。
func (b *Browser) StartScreencast(ctx context.Context, o ScreencastOptions) (*Screencast, error) {
	if o.Quality <= 0 || o.Quality > 100 {
		o.Quality = 60
	}
	if o.MaxWidth <= 0 {
		o.MaxWidth = 1600
	}
	if o.MaxHeight <= 0 {
		o.MaxHeight = 1200
	}
	s := &Screencast{b: b, notify: make(chan struct{}, 1), stop: make(chan struct{}), acks: make(chan string, 16)}
	s.cancel = b.conn.Subscribe("Page.screencastFrame", func(params json.RawMessage) { s.onFrame(params) })
	if err := b.conn.call(ctx, b.session, "Page.startScreencast", map[string]any{
		"format": "jpeg", "quality": o.Quality, "maxWidth": o.MaxWidth, "maxHeight": o.MaxHeight,
	}, nil); err != nil {
		s.cancel()
		close(s.stop)
		return nil, fmt.Errorf("CDP startScreencast 失败: %w", err)
	}
	go s.ackLoop()
	return s, nil
}

type screencastFrameParams struct {
	Data     string `json:"data"`
	Metadata struct {
		DeviceWidth  int `json:"deviceWidth"`
		DeviceHeight int `json:"deviceHeight"`
	} `json:"metadata"`
	// sessionId headless 新旧形态不同：旧 headless 发数字（1）、新发字符串——
	// 宽容收原始 JSON，ack 原样回传（实测数字形态整帧反序列化失败会被静默丢弃）。
	SessionID json.RawMessage `json:"sessionId"`
}

// onFrame 只做解码入缓冲（readLoop 里跑，必须快）；ack 排队给独立 goroutine。
func (s *Screencast) onFrame(params json.RawMessage) {
	var fp screencastFrameParams
	if err := json.Unmarshal(params, &fp); err != nil || fp.Data == "" {
		return
	}
	raw, err := base64Decode(fp.Data)
	if err != nil || len(raw) == 0 {
		return
	}
	w, h := fp.Metadata.DeviceWidth, fp.Metadata.DeviceHeight
	if w <= 0 || h <= 0 || w > 100000 || h > 100000 {
		return
	}
	s.mu.Lock()
	s.seq++
	s.data, s.width, s.height = raw, w, h
	s.mu.Unlock()
	select {
	case s.notify <- struct{}{}:
	default:
	}
	// ack 队列只保留最新一帧即可——旧帧不 ack，chrome 会持续补发最新画面
	select {
	case s.acks <- string(fp.SessionID):
	default:
		select {
		case <-s.acks:
		default:
		}
		select {
		case s.acks <- string(fp.SessionID):
		default:
		}
	}
}

func (s *Screencast) ackLoop() {
	for {
		select {
		case <-s.stop:
			return
		case rawSession := <-s.acks:
			var session any
			_ = json.Unmarshal(json.RawMessage(rawSession), &session) // 数字/字符串原样回传
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = s.b.conn.call(ctx, s.b.session, "Page.screencastFrameAck", map[string]any{"sessionId": session}, nil)
			cancel()
		}
	}
}

// Latest 返回当前缓冲帧（无帧时 ok=false）。
func (s *Screencast) Latest() (data []byte, width, height int, seq uint64, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data == nil {
		return nil, 0, 0, 0, false
	}
	return s.data, s.width, s.height, s.seq, true
}

// WaitNewer 等待 seq>after 的新帧，最多 timeout；超时但缓冲已有帧则返回该帧（心跳重发）。
// 连接死亡/已停止 → ok=false（适配器转 io.EOF，surface 诚实失败）。
func (s *Screencast) WaitNewer(ctx context.Context, after uint64, timeout time.Duration) (data []byte, width, height int, seq uint64, ok bool) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		s.mu.Lock()
		seqNow, has := s.seq, s.data != nil
		s.mu.Unlock()
		if has && seqNow > after {
			return s.Latest()
		}
		select {
		case <-ctx.Done():
			return nil, 0, 0, 0, false
		case <-s.stop:
			return nil, 0, 0, 0, false
		case <-s.b.conn.closed:
			return nil, 0, 0, 0, false
		case <-timer.C:
			if has && seqNow > after {
				return s.Latest()
			}
			if has { // 无损伤帧=画面没变——重发最新帧保心跳
				return s.Latest()
			}
			return nil, 0, 0, 0, false
		}
	}
}

// Done 在连接失败或 Stop 后关闭。
func (s *Screencast) Done() <-chan struct{} {
	return s.stop
}

// Dead 区分「真死」（CDP 连接断开）与「被 Stop」（restart 窗口）——前者才该终局化
// surface，后者由调用方换新订阅续命。
func (s *Screencast) Dead() bool {
	select {
	case <-s.b.conn.closed:
		return true
	default:
		return false
	}
}

// Stop 停订阅与 ack 循环（幂等）。
func (s *Screencast) Stop() {
	s.stopOnce.Do(func() {
		if s.cancel != nil {
			s.cancel()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.b.conn.call(ctx, s.b.session, "Page.stopScreencast", map[string]any{}, nil)
		cancel()
		close(s.stop)
	})
}
