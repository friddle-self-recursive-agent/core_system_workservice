package surfacebridge

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/pageaudit"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfaces"
	"log"
	"os"
)

// BrowserAdapter 把一个 driverless Chrome 页面变成屏幕 surface（chrome-driverless
// 同款「无 chromedriver、纯 CDP」承载）：Page.startScreencast 出帧走 screen 帧协议，
// 前端输入（pointer/wheel/key/text）经 Input.dispatch* 注入，另带 navigate/reload/login
// 控制命令——login 是「帮忙登录」的入口：凭据一次性使用，不落盘、不进 Surface 声明、
// 不打印任何日志。
//
// 承载双通道：缺省在宿主机起无头 Chrome（pageaudit.FindChrome/Launch，进程归我管）；
// 请求带 cdpEndpoint 时改为连接外部 CDP 端点（实例可指向 chrome-driverless 服务的
// /devtools WS 桥，复用其常驻 profile 登录态），此时 Close 只关自己的 target。
type BrowserAdapter struct {
	MaxBrowsers int // 进程内并发闸（缺省 2）

	slotOnce sync.Once
	slotCh   chan struct{}
}

func (a *BrowserAdapter) Info() AdapterInfo {
	return AdapterInfo{
		Kind: surfaces.KindScreen, Adapter: "browser", Profiles: []string{"frames"},
		Capabilities: surfaces.DefaultCapabilities(surfaces.KindScreen),
	}
}

type browserOpenRequest struct {
	URL         string `json:"url"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	CdpEndpoint string `json:"cdpEndpoint,omitempty"`
}

func (a *BrowserAdapter) Open(ctx context.Context, _ string, raw json.RawMessage) (HostSurface, error) {
	var req browserOpenRequest
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("browser 请求不可解析: %w", err)
		}
	}
	pageURL, err := normalizePageURL(req.URL)
	if err != nil {
		return nil, err
	}
	width, height := clampViewport(req.Width, req.Height)

	slots := a.slots()
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	released := false
	defer func() {
		if !released {
			<-slots
		}
	}()

	b, err := a.openBrowser(ctx, req.CdpEndpoint, width, height)
	if err != nil {
		return nil, err
	}
	if err := b.NavigateRaw(ctx, pageURL); err != nil {
		b.Close()
		return nil, fmt.Errorf("导航失败（%s）: %w", pageURL, err)
	}
	s := &browserSurface{
		browser: b, slots: slots,
		url: pageURL, width: width, height: height, ctx: ctx,
	}
	// 画面续命总线：任何主框架导航（地址栏命令、页面自发跳转如登录提交、刷新）都触发
	// settle + screencast 重启——换渲染器导航后旧订阅不再出帧（headless 实测），且登录
	// 提交这类导航不经过命令通道，事件是唯一可靠的感知点。
	cancelNav := b.Subscribe("Page.frameNavigated", func(json.RawMessage) { s.onNavigated() })
	s.onClose = cancelNav
	// 顺序关键（headless 实测三连）：
	// ① 换渲染器的导航窗口内 CDP 调用会瞬时报「Not attached to an active page」——先
	//    settle 等会话活；
	// ② 旧 screencast 订阅在导航后不再出帧——重启靠 frameNavigated 事件（见订阅）；
	// ③ Page.captureScreenshot 会杀死活跃的 screencast——首帧截图必须先截，后开订阅。
	s.settlePage(ctx)
	if png, ok := s.captureOnce(ctx, width, height); ok {
		s.mu.Lock()
		s.lastImg, s.lastW, s.lastH, s.lastCodecB, s.haveImg = png, width, height, 1, true
		s.mu.Unlock()
	}
	if cast, err := b.StartScreencast(ctx, pageaudit.ScreencastOptions{}); err == nil {
		s.mu.Lock()
		s.cast = cast
		s.mu.Unlock()
	}
	return s, nil
}

func (a *BrowserAdapter) slots() chan struct{} {
	a.slotOnce.Do(func() {
		max := a.MaxBrowsers
		if max <= 0 {
			max = 2
		}
		a.slotCh = make(chan struct{}, max)
	})
	return a.slotCh
}

func (a *BrowserAdapter) openBrowser(ctx context.Context, endpoint string, width, height int) (*pageaudit.Browser, error) {
	opts := pageaudit.LaunchOptions{Headless: true, Width: width, Height: height, MinNodes: 1, Timeout: 30 * time.Second}
	if strings.TrimSpace(endpoint) != "" {
		return pageaudit.Attach(ctx, endpoint, opts)
	}
	return pageaudit.Launch(ctx, opts)
}

// normalizePageURL 只放行 http/https 绝对地址（file://、chrome:// 等一律拒绝——
// 这个浏览器跑在宿主机上，能读本地文件=能开内部页面，面不外借）。
func normalizePageURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("browser surface 需要 url（http/https）")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("url 不可解析: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("url 只支持 http/https 绝对地址（实得 scheme=%q）", u.Scheme)
	}
	u.Scheme = strings.ToLower(u.Scheme) // RFC 3986：scheme/host 大小写不敏感，导航前归一
	u.Host = strings.ToLower(u.Host)
	return u.String(), nil
}

func clampViewport(w, h int) (int, int) {
	if w <= 0 {
		w = 1280
	}
	if h <= 0 {
		h = 800
	}
	if w < 400 {
		w = 400
	}
	if w > 3840 {
		w = 3840
	}
	if h < 300 {
		h = 300
	}
	if h > 2160 {
		h = 2160
	}
	return w, h
}

type browserSurface struct {
	browser *pageaudit.Browser
	cast    *pageaudit.Screencast
	slots   chan struct{}
	url     string
	width   int
	height  int
	ctx     context.Context

	mu         sync.Mutex
	navMu      sync.Mutex // afterNavigation 串行闸（frameNavigated 事件可能连发）
	restarting bool       // 续命进行中=跳过重复触发
	lastImg    []byte
	lastW      int
	lastH      int
	lastCodecB byte   // 最近下发帧的封装格式（1=PNG 首帧截图，2=JPEG screencast）
	lastSeq    uint64 // 已下发到流的最新 screencast 序号
	lastX      float64
	lastY      float64
	haveImg    bool
	closed     bool
	once       sync.Once
	onClose    func() // frameNavigated 订阅取消口（Close 时摘除）
}

func (s *browserSurface) Meta() map[string]any {
	return map[string]any{"format": "frames", "source": "browser", "url": s.url}
}

func (s *browserSurface) Capabilities() []string {
	return surfaces.DefaultCapabilities(surfaces.KindScreen)
}

func (s *browserSurface) Read([]byte) (int, error) { return 0, io.EOF }
func (s *browserSurface) Write([]byte) (int, error) {
	return 0, errUnsupportedProfile
}
func (s *browserSurface) Resize(int, int) error { return nil }
func (s *browserSurface) HTTP(context.Context, HTTPRequest, io.Reader) (HTTPResponse, error) {
	return HTTPResponse{}, errUnsupportedProfile
}
func (s *browserSurface) WS(context.Context, HTTPRequest) (WSUpgrade, error) {
	return WSUpgrade{}, errUnsupportedProfile
}
func (s *browserSurface) Artifact(string) (io.ReadCloser, string, int64, error) {
	return nil, "", 0, errUnsupportedProfile
}

// NextFrame 出一帧。容错纪律：宿主侧帧循环对错误零容忍（任何 error=停流终局化），
// 所以这里只在「CDP 连接真死」时返回 io.EOF；restart 窗口/开屏早期一律内部等待重试，
// 心跳兜底保证调用方总能在 ~1s 量级拿到一帧。
func (s *browserSurface) NextFrame(ctx context.Context) ([]byte, error) {
	for {
		s.mu.Lock()
		closed, cast, have, img, lw, lh, lc, after := s.closed, s.cast, s.haveImg, s.lastImg, s.lastW, s.lastH, s.lastCodecB, s.lastSeq
		s.mu.Unlock()
		if closed {
			return nil, io.EOF
		}
		if cast != nil {
			data, w, h, seq, ok := cast.WaitNewer(ctx, after, time.Second)
			if ok {
				s.mu.Lock()
				s.lastSeq, s.lastCodecB = seq, 2
				s.mu.Unlock()
				return wrapFrame(2, w, h, data), nil // screencast 固定 jpeg
			}
			if cast.Dead() { // CDP 连接断开=真死；被 Stop（restart 窗口）不算
				return nil, io.EOF
			}
		}
		if have { // 心跳：画面没变/订阅重启动窗口——重发最近一帧
			return wrapFrame(lc, lw, lh, img), nil
		}
		// 开屏极早期（无 screencast 帧也无截图底帧）：短暂等待再试，不外抛瞬态错误
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// settlePage 等导航落地：会话内任何 eval 响应即认为渲染器已换好（换页窗口内 CDP 调用
// 瞬时报「Not attached to an active page」，eval 探活是最轻的判据）。返回 false=超时。
func (s *browserSurface) settlePage(ctx context.Context) bool {
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return false
		}
		var out any
		if err := s.browser.EvalJSON(ctx, "1", &out); err == nil {
			return true
		}
		time.Sleep(120 * time.Millisecond)
	}
	return false
}

// swapCast 换 screencast 订阅（nil=先摘下），返回旧订阅。
func (s *browserSurface) swapCast(c *pageaudit.Screencast) *pageaudit.Screencast {
	s.mu.Lock()
	old := s.cast
	s.cast = c
	s.mu.Unlock()
	return old
}

// onNavigated frameNavigated 事件入口：串行去重后异步续命（事件回调在 readLoop 里，
// 必须立刻返回）。
func (s *browserSurface) onNavigated() {
	s.navMu.Lock()
	if s.restarting || s.closed {
		s.navMu.Unlock()
		return
	}
	s.restarting = true
	s.navMu.Unlock()
	go func() {
		defer func() {
			s.navMu.Lock()
			s.restarting = false
			s.navMu.Unlock()
		}()
		s.afterNavigation()
	}()
}

// afterNavigation 换页后的续命：settle → 重开 screencast（旧订阅在导航后不再出帧，
// headless 实测）。失败留心跳路径兜底；「already active」=先 stop 再重试一次。
func (s *browserSurface) afterNavigation() {
	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	defer cancel()
	settled := s.settlePage(ctx)
	s.debugNav("settle=%v", settled)
	old := s.swapCast(nil)
	if old != nil {
		old.Stop()
	}
	cast, err := s.browser.StartScreencast(ctx, pageaudit.ScreencastOptions{})
	if err != nil {
		// chrome 对重复 start 报 already active——显式 stop 后重试一次
		_ = s.browser.StopScreencast(ctx)
		cast, err = s.browser.StartScreencast(ctx, pageaudit.ScreencastOptions{})
		if err != nil {
			s.debugNav("start 失败: %v", err)
			return
		}
	}
	s.swapCast(cast)
	s.debugNav("重启完成")
}

// debugNav 导航续命诊断（只落状态与错误，不落任何页面内容）。
func (s *browserSurface) debugNav(format string, args ...any) {
	if os.Getenv("CORE_DEBUG_SURFACE_INPUT") == "" {
		return
	}
	log.Printf("surface-browser nav: "+format, args...)
}

// captureOnce 一次性 PNG 截图（首帧兜底）。
func (s *browserSurface) captureOnce(ctx context.Context, w, h int) (img []byte, ok bool) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	raw, err := s.browser.Screenshot(cctx, w, h, false)
	if err != nil || len(raw) == 0 {
		return nil, false
	}
	return raw, true
}

// Input 语义输入 → CDP 注入。除 pointer/wheel/key/text 外，支持 command 型控制：
// Code=命令名，Text=base64(JSON) 载荷（navigate / reload / login）。
func (s *browserSurface) Input(events []InputEvent) error {
	var firstErr error
	for _, ev := range events {
		if err := s.inputOne(ev); err != nil {
			// 输入链路的上层（宿主/流）吞错——诊断只在显式开关下落日志，且只落
			// 事件类型与错误文本，绝不落事件载荷（login 载荷=凭据，零日志）。
			if os.Getenv("CORE_DEBUG_SURFACE_INPUT") != "" {
				kind := ev.Type
				if ev.Type == "command" {
					kind = "command:" + ev.Code
				}
				log.Printf("surface-browser input surface=%s kind=%s err=%v", "browser", kind, err)
			}
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

func (s *browserSurface) inputOne(ev InputEvent) error {
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()
	switch ev.Type {
	case "pointer":
		return s.pointer(ctx, ev)
	case "wheel":
		return s.wheel(ctx, ev)
	case "key":
		return s.key(ctx, ev)
	case "text":
		if strings.TrimSpace(ev.Text) == "" {
			return nil
		}
		return s.browser.InsertText(ctx, ev.Text)
	case "command":
		return s.command(ctx, ev)
	default:
		return nil // 未知事件忽略（协议向后兼容）
	}
}

func (s *browserSurface) pointer(ctx context.Context, ev InputEvent) error {
	typ := "mouseMoved"
	switch strings.ToLower(ev.Action) {
	case "down":
		typ = "mousePressed"
	case "up":
		typ = "mouseReleased"
	}
	x, y := ev.X, ev.Y
	s.mu.Lock()
	if x != 0 || y != 0 {
		s.lastX, s.lastY = x, y
	}
	s.mu.Unlock()
	button := "none"
	clickCount := 0
	if typ != "mouseMoved" {
		button, clickCount = mouseButtonName(ev.Button), 1
	}
	return s.browser.DispatchMouse(ctx, pageaudit.MouseAction{
		Type: typ, X: x, Y: y, Button: button, Buttons: ev.Buttons,
		ClickCount: clickCount, Modifiers: pageaudit.ModifiersBitmask(ev.Modifiers),
	})
}

func (s *browserSurface) wheel(ctx context.Context, ev InputEvent) error {
	s.mu.Lock()
	x, y := s.lastX, s.lastY
	s.mu.Unlock()
	if x == 0 && y == 0 {
		x, y = float64(s.width)/2, float64(s.height)/2
	}
	return s.browser.DispatchMouse(ctx, pageaudit.MouseAction{
		Type: "mouseWheel", X: x, Y: y, DeltaX: ev.DX, DeltaY: ev.DY,
	})
}

// key 前端对可打印单字符会同时发 key 与 text 两个事件——key 侧跳过无修饰字符插入
// （text 侧 insertText 已覆盖，双发会重复输入）；这里只处理具名键与修饰组合键。
func (s *browserSurface) key(ctx context.Context, ev InputEvent) error {
	action := strings.ToLower(ev.Action)
	mods := pageaudit.ModifiersBitmask(ev.Modifiers)
	key := ev.Key
	if action != "up" && len(key) == 1 && mods == 0 {
		return nil // 可打印字符交给 text 事件
	}
	typ := "rawKeyDown"
	if action == "up" {
		typ = "keyUp"
	} else {
		typ = "keyDown"
	}
	text := ""
	if typ == "keyDown" && key == "Enter" {
		text = "\r"
	}
	return s.browser.DispatchKey(ctx, pageaudit.KeyAction{
		Type: typ, Code: ev.Code, Key: key, Text: text, Modifiers: mods,
	})
}

func (s *browserSurface) command(ctx context.Context, ev InputEvent) error {
	switch strings.ToLower(strings.TrimSpace(ev.Code)) {
	case "navigate":
		raw, err := decodeCommandPayload(ev.Text)
		if err != nil {
			return err
		}
		var p struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return fmt.Errorf("navigate 载荷不可解析: %w", err)
		}
		pageURL, err := normalizePageURL(p.URL)
		if err != nil {
			return err
		}
		s.mu.Lock()
		s.url = pageURL
		s.mu.Unlock()
		// 画面续命由 Page.frameNavigated 事件统一触发（见 Open 的订阅），这里只导航
		return s.browser.NavigateRaw(ctx, pageURL)
	case "reload":
		return s.browser.Reload(ctx)
	case "login":
		return s.commandLogin(ctx, ev.Text)
	default:
		return fmt.Errorf("未知命令 %q", ev.Code)
	}
}

// commandLogin 「帮忙登录」：凭据 base64(JSON) 一次性进内存，用完即弃——
// 不写 Surface 声明、不写日志、不落任何存储。
func (s *browserSurface) commandLogin(ctx context.Context, payload string) error {
	raw, err := decodeCommandPayload(payload)
	if err != nil {
		return err
	}
	var p struct {
		Username         string `json:"username"`
		Password         string `json:"password"`
		UsernameSelector string `json:"usernameSelector,omitempty"`
		PasswordSelector string `json:"passwordSelector,omitempty"`
		SubmitSelector   string `json:"submitSelector,omitempty"`
		Submit           *bool  `json:"submit,omitempty"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("login 载荷不可解析: %w", err)
	}
	targets, err := s.locateLogin(ctx, p.UsernameSelector, p.PasswordSelector, p.SubmitSelector)
	if err != nil {
		return err
	}
	submit := p.Submit == nil || *p.Submit
	if targets.User != nil {
		if err := s.fillField(ctx, targets.User, p.Username); err != nil {
			return fmt.Errorf("填写用户名失败: %w", err)
		}
	}
	if targets.Pass != nil {
		if err := s.fillField(ctx, targets.Pass, p.Password); err != nil {
			return fmt.Errorf("填写密码失败: %w", err)
		}
	}
	if submit && targets.Submit != nil {
		if err := s.clickPoint(ctx, targets.Submit); err != nil {
			return fmt.Errorf("点击提交失败: %w", err)
		}
	}
	return nil
}

type loginPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type loginTargets struct {
	User   *loginPoint `json:"user"`
	Pass   *loginPoint `json:"pass"`
	Submit *loginPoint `json:"submit"`
}

// locateLogin 找到登录表单的控件视口坐标：显式选择器优先，缺省启发式（可见密码框 →
// 同表单最后一个可见文本框=用户名 → 表单 submit 按钮）。先 scrollIntoView 再取中心，
// 返回值即帧坐标（deviceScaleFactor=1，CSS 像素=帧像素）。
func (s *browserSurface) locateLogin(ctx context.Context, userSel, passSel, submitSel string) (*loginTargets, error) {
	u, pa, su := "null", "null", "null"
	if v, err := json.Marshal(userSel); err == nil && userSel != "" {
		u = string(v)
	}
	if v, err := json.Marshal(passSel); err == nil && passSel != "" {
		pa = string(v)
	}
	if v, err := json.Marshal(submitSel); err == nil && submitSel != "" {
		su = string(v)
	}
	expr := `(() => {
		const K = 'data-cored-login-target';
		const out = { ok: false, reason: '', user: null, pass: null, submit: null };
		const visible = (el) => { if (!el) return false; const r = el.getBoundingClientRect(); const st = getComputedStyle(el); return r.width > 0 && r.height > 0 && st.visibility !== 'hidden' && st.display !== 'none'; };
		const center = (el) => { el.scrollIntoView({ block: 'center' }); const r = el.getBoundingClientRect(); return { x: Math.round(r.left + r.width / 2), y: Math.round(r.top + r.height / 2) }; };
		document.querySelectorAll('[' + K + ']').forEach((el) => el.removeAttribute(K));
		let pw = ` + pa + ` ? document.querySelector(` + pa + `) : null;
		if (!pw) pw = [...document.querySelectorAll('input[type=password]')].filter(visible)[0];
		if (!pw) { out.reason = 'no-visible-password-field'; return out; }
		const form = pw.closest('form') || pw.parentElement;
		let user = ` + u + ` ? document.querySelector(` + u + `) : null;
		if (!user) {
			const fields = [...(form ? form.querySelectorAll('input') : document.querySelectorAll('input'))].filter((el) => el !== pw && visible(el) && !['hidden','checkbox','radio','submit','button','file'].includes((el.getAttribute('type') || 'text').toLowerCase()));
			user = fields.length ? fields[fields.length - 1] : null;
		}
		let submit = ` + su + ` ? document.querySelector(` + su + `) : null;
		if (!submit && form) submit = form.querySelector('button[type="submit"], input[type="submit"]') || [...form.querySelectorAll('button')].filter(visible).pop() || null;
		out.pass = center(pw);
		if (user) out.user = center(user);
		if (submit) out.submit = center(submit);
		out.ok = true;
		return out;
	})()`
	var res struct {
		OK     bool        `json:"ok"`
		Reason string      `json:"reason"`
		User   *loginPoint `json:"user"`
		Pass   *loginPoint `json:"pass"`
		Submit *loginPoint `json:"submit"`
	}
	if err := s.browser.EvalJSON(ctx, expr, &res); err != nil {
		return nil, fmt.Errorf("定位登录控件失败: %w", err)
	}
	if !res.OK {
		return nil, fmt.Errorf("登录控件定位失败（%s）", strings.TrimSpace(res.Reason))
	}
	return &loginTargets{User: res.User, Pass: res.Pass, Submit: res.Submit}, nil
}

// fillField 点击聚焦后 insertText（真实输入管线，React 受控组件也认）。
func (s *browserSurface) fillField(ctx context.Context, p *loginPoint, value string) error {
	if err := s.clickPoint(ctx, p); err != nil {
		return err
	}
	time.Sleep(120 * time.Millisecond)
	if strings.TrimSpace(value) == "" {
		return nil
	}
	tctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return s.browser.InsertText(tctx, value)
}

func (s *browserSurface) clickPoint(ctx context.Context, p *loginPoint) error {
	if p == nil {
		return nil
	}
	for _, typ := range []string{"mouseMoved", "mousePressed", "mouseReleased"} {
		if err := s.browser.DispatchMouse(ctx, pageaudit.MouseAction{
			Type: typ, X: p.X, Y: p.Y, Button: "left", Buttons: 1, ClickCount: 1,
		}); err != nil {
			return err
		}
		time.Sleep(60 * time.Millisecond)
	}
	return nil
}

// decodeCommandPayload 解 base64 命令载荷（空/超限=错误；16KB 上限防滥用）。
func decodeCommandPayload(b64 string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, fmt.Errorf("命令载荷 base64 解码失败: %w", err)
	}
	if len(raw) == 0 || len(raw) > 16<<10 {
		return nil, errors.New("命令载荷为空或超限")
	}
	return raw, nil
}

func mouseButtonName(b int) string {
	switch b {
	case 1:
		return "middle"
	case 2:
		return "right"
	default:
		return "left"
	}
}

// wrapFrame 屏幕帧封装 [codec:1][width:4][height:4][image]（大端，与前端
// parseScreenFrame 对齐；codec 1=PNG 2=JPEG）。
func wrapFrame(codec byte, w, h int, img []byte) []byte {
	frame := make([]byte, 9+len(img))
	frame[0] = codec
	binary.BigEndian.PutUint32(frame[1:5], uint32(w))
	binary.BigEndian.PutUint32(frame[5:9], uint32(h))
	copy(frame[9:], img)
	return frame
}

func (s *browserSurface) Close() error {
	s.once.Do(func() {
		s.navMu.Lock()
		s.closed = true
		s.navMu.Unlock()
		if s.onClose != nil {
			s.onClose() // 摘 frameNavigated 订阅（闭包持有 s，防续命 goroutine 复活）
		}
		if s.cast != nil {
			s.cast.Stop()
		}
		if s.browser != nil {
			s.browser.Close()
		}
		select {
		case <-s.slots:
		default:
		}
	})
	return nil
}
