// routes_browser_sessions.go —— 「对着产品页面编辑文档」的页面会话入口。
//
// 打开一个 driverless Chrome 页面 surface（Kind=screen / Adapter=browser），文档编辑页
// 的页面坞经它内嵌产品页面并做登录协助。只开「会话」这一个口子：后续 attach/stream/
// close 全部复用 /v1/surfaces 既有路由（ticket + UserOnly 已限定归属人）；navigate/
// reload/login 走 stream WS 的 input/command 事件（surfacebridge.BrowserAdapter 内部
// 处理，凭据一次性使用不落盘），因此这里不需要也不设置任何转发凭据的端点。
package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfaces"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// WithBrowserSessions injects the instance-level accessors
// (scheme runtime.browserSurface.{cdpEndpoint,connector})。nil/空=本机起无头 Chrome、
// 连接器按「声明了 browser 适配器的 ConnectorOps」扫描。
func WithBrowserSessions(cdpEndpoint func() string, connector func() string) Option {
	return func(o *options) { o.browserCdpEndpoint = cdpEndpoint; o.browserConnector = connector }
}

// resolveBrowserConnector 定位页面宿主连接器：实例配置叶优先，否则扫 global 作用域
// ConnectorOps 声明（第一个声明 screen/browser 的）。找不到=诚实 503，不猜。
func resolveBrowserConnector(d *deps, ctx context.Context) (string, error) {
	if d.o.browserConnector != nil {
		if name := strings.TrimSpace(d.o.browserConnector()); name != "" {
			return name, nil
		}
	}
	if d.objects == nil {
		return "", surfaces.Errorf("adapter_unavailable", "页面宿主未配置：声明带 browser 适配器的 ConnectorOps，或设 runtime.browserSurface.connector")
	}
	rows, err := d.objects.List(ctx, schemelib.KindConnectorOps, "global")
	if err != nil {
		rows = nil
	}
	for _, obj := range rows {
		if obj == nil || obj.Name == "" {
			continue
		}
		decl, perr := surfaces.ParseDeclaration(obj.Name, obj.Content)
		if perr != nil {
			continue
		}
		if decl.Supports(surfaces.KindScreen, "browser") {
			return obj.Name, nil
		}
	}
	return "", surfaces.Errorf("adapter_unavailable", "没有声明 browser 页面适配器的 ConnectorOps——在带 Chrome 的宿主 ConnectorOps 上声明 surfaces: [{kind: screen, adapter: browser}]")
}

func browserSessionKey(pageURL string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(pageURL)))
	return "page:" + hex.EncodeToString(sum[:8])
}

// browserSessionAllowed 快速预检 URL（权威校验在 BrowserAdapter 内再走一遍）。
func browserSessionAllowed(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// browserSessionTitle 从 URL 取个可读标题（路径段，退化到 host）。
func browserSessionTitle(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "产品页面"
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	for i := len(segs) - 1; i >= 0; i-- {
		if segs[i] != "" {
			return u.Host + " · " + segs[i]
		}
	}
	return u.Host
}

// browserSessionActive 找同一 URL 上仍活跃的页面 surface（同人同址复用，不重开浏览器）。
// ListFilter 没有 CreatedBy 维度，循环内自筛。
func browserSessionActive(d *deps, actor, pageURL string) *surfaces.Surface {
	key := browserSessionKey(pageURL)
	var newest *surfaces.Surface
	for _, s := range d.o.surfaceMgr.List(surfaces.ListFilter{}) {
		if s == nil || s.CreatedBy != actor || s.Key != key || s.Adapter != "browser" {
			continue
		}
		switch s.State {
		case surfaces.StateClosed, surfaces.StateExpired, surfaces.StateFailed:
			continue
		}
		if newest == nil || s.CreatedAt.After(newest.CreatedAt) {
			newest = s
		}
	}
	return newest
}

func registerBrowserSessionRoutes(d *deps, mux *http.ServeMux) {
	if d.o == nil || d.o.surfaceMgr == nil || d.o.surfaceBridge == nil {
		// Surface 面未装配=功能整体缺席，落到全局 404/405。
		return
	}
	mux.HandleFunc("POST /v1/browser-sessions", browserSessionOpenHandler(d))
	mux.HandleFunc("GET /v1/browser-sessions", browserSessionListHandler(d))
}

func browserSessionOpenHandler(d *deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
		if d.o.surfaceMgr == nil || d.o.surfaceBridge == nil {
			fail(503, "页面会话服务不可用")
			return
		}
		// 主体口径与 surfaceAccessAllowed 一致：local-trust（无认证装配）放行
		// （surfaceActor 把该形态折成 actor=local）；只有认证装配且匿名才拒。
		actor, sub := surfaceActor(r)
		if actor == "anonymous" || sub == nil {
			fail(401, "需要登录")
			return
		}
		if strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0]) != "application/json" {
			fail(415, "请提交 JSON")
			return
		}
		var req struct {
			URL    string `json:"url"`
			Width  int    `json:"width,omitempty"`
			Height int    `json:"height,omitempty"`
			Fresh  bool   `json:"fresh,omitempty"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil || strings.TrimSpace(req.URL) == "" {
			fail(400, "请提交要打开的页面 url")
			return
		}
		if !browserSessionAllowed(req.URL) {
			fail(422, "url 只支持 http/https 绝对地址")
			return
		}
		if !req.Fresh {
			if s := browserSessionActive(d, sub.ID(), req.URL); s != nil {
				writeJSON(w, http.StatusOK, map[string]any{"surface": surfaces.Public(s), "reused": true, "href": "/?surface=" + s.ID})
				return
			}
		}
		openReq := map[string]any{"url": strings.TrimSpace(req.URL), "width": req.Width, "height": req.Height}
		if d.o.browserCdpEndpoint != nil {
			if ep := strings.TrimSpace(d.o.browserCdpEndpoint()); ep != "" {
				openReq["cdpEndpoint"] = ep // 实例把它指向 chrome-driverless 的 /devtools WS 桥即复用常驻 profile
			}
		}
		connCtx := repository.WithDocumentAccess(r.Context(), sub.ID(), func(_, action string) bool { return action == "read" })
		connector, cerr := resolveBrowserConnector(d, connCtx)
		if cerr != nil {
			writeSurfaceError(w, cerr)
			return
		}
		raw, err := json.Marshal(openReq)
		if err != nil {
			fail(500, "页面请求编码失败")
			return
		}
		interactive := true
		s, err := d.o.surfaceMgr.Request(r.Context(), surfaces.Request{
			Kind: surfaces.KindScreen, Adapter: "browser", Title: browserSessionTitle(req.URL), Hint: strings.TrimSpace(req.URL),
			Purpose: "page-edit", Connector: connector, CreatedBy: sub.ID(), Key: browserSessionKey(req.URL),
			Interactive: &interactive, UserOnly: true, Persistent: false,
			ExpiresIn: 4 * time.Hour, Request: raw,
			Meta: map[string]any{"source": "doc-page-dock"},
		})
		if err != nil {
			writeSurfaceError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"surface": surfaces.Public(s), "href": "/?surface=" + s.ID})
	}
}

func browserSessionListHandler(d *deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
		if d.o.surfaceMgr == nil {
			fail(503, "页面会话服务不可用")
			return
		}
		actor, sub := surfaceActor(r)
		if actor == "anonymous" || sub == nil {
			fail(401, "需要登录")
			return
		}
		rows := make([]map[string]any, 0)
		for _, s := range d.o.surfaceMgr.List(surfaces.ListFilter{}) {
			if s == nil || s.CreatedBy != sub.ID() || s.Adapter != "browser" {
				continue
			}
			switch s.State {
			case surfaces.StateClosed, surfaces.StateExpired, surfaces.StateFailed:
				continue
			}
			rows = append(rows, map[string]any{"surface": surfaces.Public(s)})
		}
		writeJSON(w, http.StatusOK, map[string]any{"sessions": rows})
	}
}
