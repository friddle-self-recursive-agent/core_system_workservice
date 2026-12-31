// cdp.go —— page-audit 的渲染面（Chrome DevTools Protocol 最小客户端，依赖仅 coder/websocket）。
//
// 为什么不用 playwright/selenium/外部截图服务：
//   - cored 所在宿主（friddle-recrusive-system）没有 docker，也没有 node 运行面的保证；
//   - 这台机器上已有 chrome-headless-shell（playwright 缓存里的二进制，单文件可直接跑）；
//   - 截图必须等 SPA 真渲染完（`--screenshot` 一次性 CLI 拿到的是一张白页——实测 1280×900
//     只有 5.3KB 全白），所以要能「导航→等就绪→取图→取量化指标」，CDP 是唯一稳的形态。
//
// page-audit 路径只用请求/响应，不订阅事件：就绪判定一律轮询 Runtime.evaluate（awaitPromise），
// 少一层事件状态机就少一类「事件丢了永远等」的挂死。唯一的例外是 browser surface 的
// 连续画面（cdp_screencast.go）：Page.startScreencast 只能走事件——订阅面收窄到显式
// Subscribe 的调用方（cdpConn.Subscribe），page-audit 行为不受影响。
package pageaudit

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	neturl "net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
)

// ChromeCandidates chrome 可执行文件缺省探测序列（env CORE_SYSTEM_CHROME 优先）。
var ChromeCandidates = []string{
	"/usr/bin/chromium",
	"/usr/bin/chromium-browser",
	"/usr/bin/google-chrome",
	"/usr/bin/google-chrome-stable",
	"/opt/google/chrome/chrome",
	"/root/.cache/ms-playwright/chromium_headless_shell-1200/chrome-headless-shell-linux64/chrome-headless-shell",
}

// chromeGlob playwright 缓存里的 headless shell（版本号会漂，按模式兜底探测）。
const chromeGlob = "~/.cache/ms-playwright/chromium_headless_shell-*/chrome-headless-shell-linux64/chrome-headless-shell"

// FindChrome 解析 chrome 可执行文件（env 显式值=权威；否则候选序列 + playwright 缓存 glob）。
func FindChrome() (string, error) {
	if p := strings.TrimSpace(os.Getenv("CORE_SYSTEM_CHROME")); p != "" {
		if isExec(p) {
			return p, nil
		}
		return "", fmt.Errorf("CORE_SYSTEM_CHROME=%s 不可执行", p)
	}
	for _, p := range ChromeCandidates {
		if isExec(p) {
			return p, nil
		}
	}
	home, _ := os.UserHomeDir()
	if home != "" {
		pat := strings.Replace(chromeGlob, "~", home, 1)
		if hits, _ := filepath.Glob(pat); len(hits) > 0 {
			for i := len(hits) - 1; i >= 0; i-- { // 取版本号最大的一个
				if isExec(hits[i]) {
					return hits[i], nil
				}
			}
		}
	}
	return "", fmt.Errorf("找不到 chrome/chromium 可执行文件（设 CORE_SYSTEM_CHROME 指定；候选 %s）",
		strings.Join(ChromeCandidates, " | "))
}

func isExec(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

// Browser 一个浏览器进程 + 一个被 attach 的 target session（page-audit 单 run 复用）。
//
// owned=false（Attach 路径）时不持有进程：连接的是外部 CDP 端点（如 chrome-driverless
// 服务的 /devtools WS 桥），Close 只关自己开的 target，绝不 Browser.close 别人的浏览器。
type Browser struct {
	cmd      *exec.Cmd
	conn     *cdpConn
	session  string
	targetID string // Attach 路径记录自己开的 target，Close 只关它
	owned    bool   // true=Launch 起的进程归我管（杀进程+清临时目录+还并发闸）
	userDir  string
	minNodes int
	closed   int32
	release  func() // chrome 并发闸归还口（Launch 注入；Close 成功路径归还一次）
}

// LaunchOptions 启动参数（宽高缺省 1280×900——控制台设计基准；WAIT 由调用方控制）。
type LaunchOptions struct {
	Headless bool
	ExecPath string
	Width    int
	Height   int
	Timeout  time.Duration
	// MinNodes 就绪判据的 DOM 节点下限（0=缺省 60）。
	MinNodes int
	// Host 鉴权 cookie 的域（缺省从导航 URL 取）。
	Host string
}

// SetCookie 注入鉴权 cookie（"name=value"；HttpOnly/secure 按控制台网关口径设）。
// 鉴权网关后的静态资源（401）只有带上这个 Cookie 才拿得到——缺它=页面白屏。
func (b *Browser) SetCookie(ctx context.Context, pair, rawURL string) error {
	name, value, ok := strings.Cut(pair, "=")
	if !ok || strings.TrimSpace(name) == "" || value == "" {
		return fmt.Errorf("cookie 需为 name=value 形式（实得长度 %d）", len(pair))
	}
	if err := b.conn.call(ctx, b.session, "Network.enable", map[string]any{}, nil); err != nil {
		return err
	}
	// #390：secure 按 URL scheme 判（https=true；http 控制台如 127.0.0.1:port 一律 false——
	// secure cookie 在非安全源 http 上被浏览器拒绝发送，注入了也白注入）。
	secure := true
	if u, perr := neturl.Parse(rawURL); perr == nil && u.Scheme == "http" {
		secure = false
	}
	params := map[string]any{
		"name": strings.TrimSpace(name), "value": value,
		"path": "/", "secure": secure, "httpOnly": true, "sameSite": "Lax",
	}
	if rawURL != "" {
		params["url"] = rawURL // about:blank 阶段无归属域，按目标 URL 挂（同宿主后续导航即带上）
	}
	var res struct {
		Success bool `json:"success"`
	}
	if err := b.conn.call(ctx, b.session, "Network.setCookie", params, &res); err != nil {
		return err
	}
	if !res.Success {
		return fmt.Errorf("Network.setCookie 未生效（name=%s url=%s）", strings.TrimSpace(name), rawURL)
	}
	return nil
}

// Launch 起一个无头 chrome 并 attach 一个空白 page target。
//
// 并发闸（issue #362 chromium 风暴实证）：入口先取进程级 chrome 并发位（缺省同时 ≤2，
// env CORE_SYSTEM_PAGEAUDIT_MAX_CHROME 可调）——满额排队，ctx 取消=显式失败；位随
// Browser.Close 归还（成功路径移交 b.release，失败路径由 defer 兜底归还）。
func Launch(ctx context.Context, o LaunchOptions) (*Browser, error) {
	if err := acquireChrome(ctx); err != nil {
		return nil, fmt.Errorf("chrome 并发闸获取失败: %w", err)
	}
	gated := false // 并发位仍归本函数所有=true；移交 Browser 或归还后翻 false
	gated = true
	defer func() {
		if gated {
			releaseChrome()
		}
	}()
	execPath := o.ExecPath
	if execPath == "" {
		p, err := FindChrome()
		if err != nil {
			return nil, err
		}
		execPath = p
	}
	if o.Width <= 0 {
		o.Width = 1280
	}
	if o.Height <= 0 {
		o.Height = 900
	}
	if o.Timeout <= 0 {
		o.Timeout = 30 * time.Second
	}
	dir, err := os.MkdirTemp("", "page-audit-chrome-")
	if err != nil {
		return nil, err
	}
	args := []string{
		"--remote-debugging-port=0",
		"--user-data-dir=" + dir,
		"--no-sandbox",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-dev-shm-usage",
		"--disable-gpu",
		"--hide-scrollbars",
		"--disable-extensions",
		"--disable-background-timer-throttling",
		"--disable-renderer-backgrounding",
		"--force-device-scale-factor=1",
		fmt.Sprintf("--window-size=%d,%d", o.Width, o.Height),
		"about:blank",
	}
	if o.Headless {
		args = append([]string{"--headless", "--disable-background-networking"}, args...)
	}
	cmd := exec.CommandContext(ctx, execPath, args...)
	// 独立进程组（issue #362 僵尸口）：chrome 的 renderer/utility 子进程随组一并可杀，
	// 否则只杀组头会留孤儿渲染进程。
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		os.RemoveAll(dir)
		return nil, fmt.Errorf("chrome 启动失败（%s）: %w", execPath, err)
	}
	b := &Browser{cmd: cmd, userDir: dir, minNodes: o.MinNodes, release: releaseChrome, owned: true}
	gated = false // 并发位移交 b（Close 归还）；以下 kill 系失败分支须显式归还
	// DevToolsActivePort：第一行端口，第二行浏览器 ws 路径（chrome 写完即表示 CDP 可连）。
	portFile := filepath.Join(dir, "DevToolsActivePort")
	deadline := time.Now().Add(o.Timeout)
	var port, wsPath string
	for {
		if raw, rerr := os.ReadFile(portFile); rerr == nil {
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if len(lines) >= 2 && strings.TrimSpace(lines[0]) != "" {
				port, wsPath = strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1])
				break
			}
		}
		if time.Now().After(deadline) {
			b.kill()
			os.RemoveAll(dir)
			releaseChrome()
			return nil, fmt.Errorf("chrome CDP 端口未就绪（%s；stderr 尾部=%s）", o.Timeout, tail(stderr.String(), 400))
		}
		select {
		case <-ctx.Done():
			b.kill()
			os.RemoveAll(dir)
			releaseChrome()
			return nil, ctx.Err()
		case <-time.After(80 * time.Millisecond):
		}
	}
	if !strings.HasPrefix(wsPath, "/") {
		wsPath = "/" + wsPath
	}
	url := fmt.Sprintf("ws://127.0.0.1:%s%s", port, wsPath)
	conn, err := dialCDP(ctx, url)
	if err != nil {
		b.kill()
		os.RemoveAll(dir)
		releaseChrome()
		return nil, fmt.Errorf("chrome CDP 连接失败（%s）: %w", url, err)
	}
	b.conn = conn
	// 建 page target（复用 about:blank，不新开窗口）→ attach（flatten=true：命令带 sessionId 直发）。
	var created struct {
		TargetID string `json:"targetId"`
	}
	if err := conn.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, &created); err != nil {
		b.Close()
		return nil, fmt.Errorf("CDP createTarget 失败: %w", err)
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err := conn.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": created.TargetID, "flatten": true}, &attached); err != nil {
		b.Close()
		return nil, fmt.Errorf("CDP attachToTarget 失败: %w", err)
	}
	b.session = attached.SessionID
	b.targetID = created.TargetID
	if err := b.setViewport(ctx, o.Width, o.Height); err != nil {
		b.Close()
		return nil, err
	}
	_ = b.conn.call(ctx, b.session, "Page.enable", map[string]any{}, nil)
	return b, nil
}

func (b *Browser) setViewport(ctx context.Context, w, h int) error {
	return b.conn.call(ctx, b.session, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width": w, "height": h, "deviceScaleFactor": 1, "mobile": false,
	}, nil)
}

// Navigate 导航并等到「文档就绪 + SPA 至少渲染出内容」+ settle 静置时间。
func (b *Browser) Navigate(ctx context.Context, url string, settle time.Duration) error {
	if err := b.conn.call(ctx, b.session, "Page.navigate", map[string]any{"url": url}, nil); err != nil {
		return fmt.Errorf("导航失败（%s）: %w", url, err)
	}
	deadline := time.Now().Add(45 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		minNodes := b.minNodes
		if minNodes <= 0 {
			minNodes = 60
		}
		v, err := b.eval(ctx, fmt.Sprintf(`(document.readyState === 'complete') && (document.querySelectorAll('*').length > %d)`, minNodes))
		if err == nil {
			if ok, _ := v.(bool); ok {
				ready = true
				break
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	if !ready {
		// 区分「打不开」与「打开了但难看」：只有拿到足够 DOM 才进入判定。
		return fmt.Errorf("页面 45s 内未渲染出内容（%s）——常见原因：静态资源 401（鉴权 cookie 缺失/过期）、网关不可达、白屏", url)
	}
	if settle > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(settle):
		}
	}
	return nil
}

// eval Runtime.evaluate（returnByValue；表达式抛错=错误返回，不静默成 nil）。
func (b *Browser) eval(ctx context.Context, expr string) (any, error) {
	var res struct {
		Result struct {
			Type  string          `json:"type"`
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := b.conn.call(ctx, b.session, "Runtime.evaluate", map[string]any{
		"expression": expr, "returnByValue": true, "awaitPromise": true,
	}, &res); err != nil {
		return nil, err
	}
	if res.ExceptionDetails != nil {
		return nil, fmt.Errorf("JS 异常: %s", res.ExceptionDetails.Text)
	}
	if len(res.Result.Value) == 0 || string(res.Result.Value) == "null" {
		return nil, nil
	}
	var v any
	if err := json.Unmarshal(res.Result.Value, &v); err != nil {
		return nil, fmt.Errorf("JS 返回值不是 JSON: %w", err)
	}
	return v, nil
}

// Screenshot 取 PNG（当前视口；fullPage 时按文档高度扩视口后截，封顶 4000px 防爆内存）。
func (b *Browser) Screenshot(ctx context.Context, width, height int, fullPage bool) ([]byte, error) {
	h := height
	if fullPage {
		if v, err := b.eval(ctx, `Math.max(document.documentElement.scrollHeight, document.body ? document.body.scrollHeight : 0)`); err == nil {
			if n, ok := v.(float64); ok && int(n) > h {
				h = int(n)
			}
		}
		if h > 4000 {
			h = 4000
		}
		if err := b.setViewport(ctx, width, h); err != nil {
			return nil, err
		}
		// 视口恢复不随调用上限取消（页面已换尺寸，不恢复会污染下一页）——但绝不能裸
		// WithoutCancel：conn.call 只看 ctx.Done，无界恢复调用在预算到点后可无限挂起
		// （整场卡死、无回执、只剩 sweep 粗杀——run 25759 断点之一）。派生 5s 上限兜住。
		defer func() {
			rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer rcancel()
			b.setViewport(rctx, width, height)
		}()
		time.Sleep(120 * time.Millisecond) // 视口变更后重排稳定
	}
	var res struct {
		Data string `json:"data"`
	}
	if err := b.conn.call(ctx, b.session, "Page.captureScreenshot", map[string]any{
		"format": "png", "fromSurface": true, "captureBeyondViewport": fullPage,
	}, &res); err != nil {
		return nil, err
	}
	raw, err := base64Decode(res.Data)
	if err != nil {
		return nil, fmt.Errorf("截图 base64 解码失败: %w", err)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("截图内容为空")
	}
	return raw, nil
}

// EvalJSON 执行返回对象/数组的表达式（对象一律 JSON.stringify 后解析——CDP 深对象不可靠）。
func (b *Browser) EvalJSON(ctx context.Context, expr string, out any) error {
	v, err := b.eval(ctx, expr)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// Close 关浏览器（幂等）。owned=true 走进程清理；attached 只关自己的 target，
// 不动外部浏览器本体（chrome-driverless 等常驻服务是共享的，Browser.close 会误杀）。
func (b *Browser) Close() {
	if b == nil || !atomic.CompareAndSwapInt32(&b.closed, 0, 1) {
		return
	}
	if b.conn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if b.owned {
			_ = b.conn.call(ctx, "", "Browser.close", map[string]any{}, nil)
		} else if b.targetID != "" {
			_ = b.conn.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": b.targetID}, nil)
		}
		cancel()
		b.conn.close()
	}
	if b.owned {
		b.kill()
		os.RemoveAll(b.userDir)
	}
	if b.release != nil { // 并发闸归还（CAS 保护——Close/kill 双路只归还一次）
		b.release()
	}
}

// kill 杀浏览器进程组并 reap（issue #362 僵尸口）：先 SIGKILL 整组（Setpgid 建的组——
// renderer/utility 子进程一并带走，不留孤儿），再 Wait 收尸组头（不 reap 会留 defunct）。
func (b *Browser) kill() {
	if b.cmd == nil || b.cmd.Process == nil {
		return
	}
	if b.cmd.Process.Pid > 0 {
		_ = syscall.Kill(-b.cmd.Process.Pid, syscall.SIGKILL) // 整组杀（含子进程）
	}
	_ = b.cmd.Process.Kill()    // 组头兜底（组杀失败的回退路径）
	_, _ = b.cmd.Process.Wait() // reap 组头——僵尸清理口
}

// ---- CDP 传输（JSON-RPC over websocket，带 sessionId 直发） ----

type cdpConn struct {
	ws      *websocket.Conn
	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan cdpResp
	err     error
	once    sync.Once
	closed  chan struct{}
	wmu     sync.Mutex // ws.Write 串行化（coder/websocket 不允许并发写；screencast ack 与命令并发后必需）

	evMu   sync.Mutex
	events map[string]map[int64]func(json.RawMessage) // method -> 订阅号 -> 处理器
	evNext int64
}

type cdpResp struct {
	ID     int64           `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	SessionID string `json:"sessionId"`
}

// Subscribe 订阅 CDP 事件（method 精确匹配）。处理器在 readLoop 里同步调用——必须
// 非阻塞（收帧存缓冲即返回，后续动作丢 goroutine/队列），否则会饿死响应分发。
// 返回取消函数；连接关闭后订阅自动失效。
func (c *cdpConn) Subscribe(method string, fn func(json.RawMessage)) (cancel func()) {
	c.evMu.Lock()
	if c.events == nil {
		c.events = map[string]map[int64]func(json.RawMessage){}
	}
	c.evNext++
	id := c.evNext
	if c.events[method] == nil {
		c.events[method] = map[int64]func(json.RawMessage){}
	}
	c.events[method][id] = fn
	c.evMu.Unlock()
	return func() {
		c.evMu.Lock()
		if c.events[method] != nil {
			delete(c.events[method], id)
		}
		c.evMu.Unlock()
	}
}

func (c *cdpConn) dispatchEvents(method string, params json.RawMessage) {
	c.evMu.Lock()
	subs := make([]func(json.RawMessage), 0, len(c.events[method]))
	for _, fn := range c.events[method] {
		subs = append(subs, fn)
	}
	c.evMu.Unlock()
	for _, fn := range subs {
		fn(params)
	}
}

func dialCDP(ctx context.Context, url string) (*cdpConn, error) {
	dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(dctx, url, &websocket.DialOptions{
		HTTPClient: &http.Client{Timeout: 15 * time.Second},
	})
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(64 << 20) // 截图 base64 可达数十 MB
	c := &cdpConn{ws: ws, pending: map[int64]chan cdpResp{}, closed: make(chan struct{})}
	go c.readLoop()
	return c, nil
}

func (c *cdpConn) readLoop() {
	for {
		_, data, err := c.ws.Read(context.Background())
		if err != nil {
			c.fail(err)
			return
		}
		var r cdpResp
		if json.Unmarshal(data, &r) != nil {
			continue
		}
		if r.ID == 0 {
			if r.Method != "" {
				c.dispatchEvents(r.Method, r.Params) // 事件订阅见 Subscribe（处理器须非阻塞）
			}
			continue
		}
		c.mu.Lock()
		ch, ok := c.pending[r.ID]
		delete(c.pending, r.ID)
		c.mu.Unlock()
		if ok {
			ch <- r
			close(ch)
		}
	}
}

func (c *cdpConn) fail(err error) {
	c.once.Do(func() {
		c.mu.Lock()
		c.err = err
		c.mu.Unlock()
		close(c.closed)
	})
}

func (c *cdpConn) close() {
	c.once.Do(func() {
		c.mu.Lock()
		c.err = fmt.Errorf("CDP 连接已关闭")
		c.mu.Unlock()
		close(c.closed)
	})
	_ = c.ws.Close(websocket.StatusNormalClosure, "")
}

func (c *cdpConn) call(ctx context.Context, session, method string, params any, out any) error {
	if params == nil {
		params = map[string]any{}
	}
	ch := make(chan cdpResp, 1)
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return err
	}
	c.nextID++
	id := c.nextID
	c.pending[id] = ch
	c.mu.Unlock()

	msg := map[string]any{"id": id, "method": method, "params": params}
	if session != "" {
		msg["sessionId"] = session
	}
	buf, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	c.wmu.Lock()
	werr := c.ws.Write(wctx, websocket.MessageText, buf)
	c.wmu.Unlock()
	if werr != nil {
		c.fail(werr)
		return fmt.Errorf("CDP 写失败（%s）: %w", method, werr)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.closed:
		c.mu.Lock()
		err := c.err
		c.mu.Unlock()
		return err
	case r := <-ch:
		if r.Error != nil {
			return fmt.Errorf("CDP %s 失败: %s", method, r.Error.Message)
		}
		if out != nil && len(r.Result) > 0 {
			if err := json.Unmarshal(r.Result, out); err != nil {
				return fmt.Errorf("CDP %s 回执解析失败: %w", method, err)
			}
		}
		return nil
	}
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}
