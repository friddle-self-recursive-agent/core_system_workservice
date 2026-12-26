// routes_surfaces.go —— 远程界面（Surface）用户面/宿主面 HTTP 路由。
//
// 用户面（/v1/surfaces*）：列表、详情、attach 票据、终端 WS、web 代理、控制权、
// 关闭、外部链接跳转。宿主面（/v1/surface-hosts/*、POST /v1/surfaces/requests）：
// 反向注册/连接（SBP over WS）、连接器声明界面请求。控制面逻辑在 internal/surfaces，
// 数据面转发在 internal/surfacebridge；本文件只做 HTTP/WS 适配与鉴权映射。
package apiserver

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfacebridge"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfaces"
)

// WithSurfaces injects the Surface control plane and data plane. hostToken gates
// the host/connector-facing endpoints (CORE_SYSTEM_SURFACE_HOST_TOKEN).
func WithSurfaces(mgr *surfaces.Manager, bridge *surfacebridge.Bridge, hostToken string) Option {
	return func(o *options) {
		o.surfaceMgr = mgr
		o.surfaceBridge = bridge
		o.surfaceHostToken = strings.TrimSpace(hostToken)
	}
}

func registerSurfaceRoutes(d *deps, mux *http.ServeMux) {
	if d.o == nil || d.o.surfaceMgr == nil || d.o.surfaceBridge == nil {
		// Surface face is entirely absent when the manager is not assembled;
		// requests fall through to the global 404/405 handler.
		return
	}
	mux.HandleFunc("GET /v1/surfaces", surfaceListHandler(d))
	mux.HandleFunc("GET /v1/surfaces/{id}", surfaceGetHandler(d))
	mux.HandleFunc("POST /v1/surfaces/{id}/attach", surfaceAttachHandler(d))
	mux.HandleFunc("GET /v1/surfaces/{id}/stream", surfaceTerminalStreamHandler(d))
	mux.HandleFunc("/v1/surfaces/{id}/proxy/", surfaceProxyHandler(d))
	mux.HandleFunc("POST /v1/surfaces/{id}/control", surfaceControlHandler(d))
	mux.HandleFunc("POST /v1/surfaces/{id}/close", surfaceCloseHandler(d))
	mux.HandleFunc("GET /v1/surfaces/{id}/open", surfaceOpenTargetHandler(d))
	mux.HandleFunc("POST /v1/surfaces/requests", surfaceRequestHandler(d))
	mux.HandleFunc("POST /v1/surface-hosts/register", surfaceHostRegisterHandler(d))
	mux.HandleFunc("GET /v1/surface-hosts/{id}/connect", surfaceHostConnectHandler(d))
}

func surfaceErrStatus(err error) (int, string) {
	var se *surfaces.Error
	if errors.As(err, &se) {
		code := se.Code
		switch code {
		case "permission_denied", "policy_denied":
			return http.StatusForbidden, code
		case "not_found":
			return http.StatusNotFound, code
		case "closed", "expired":
			return http.StatusGone, code
		case "host_offline", "adapter_unavailable":
			return http.StatusServiceUnavailable, code
		case "busy", "not_ready", "unsupported_kind", "not_interactive", "closed_control":
			return http.StatusConflict, code
		case "timeout":
			return http.StatusGatewayTimeout, code
		default:
			return http.StatusBadRequest, code
		}
	}
	return http.StatusInternalServerError, "internal"
}

func writeSurfaceError(w http.ResponseWriter, err error) {
	status, code := surfaceErrStatus(err)
	msg := err.Error()
	var se *surfaces.Error
	if errors.As(err, &se) && se.Message != "" {
		msg = se.Message
	}
	writeJSON(w, status, map[string]string{"error": msg, "code": code})
}

func surfaceActor(r *http.Request) (string, *permission.Subject) {
	sub := subjectFrom(r, nil)
	actor := sub.ID()
	if actor == "anonymous" {
		if authenticatedSubject(r) {
			actor = "authenticated"
		} else {
			actor = "local"
		}
	}
	return actor, sub
}

// surfaceAccessAllowed keeps access consistent with existing agent-terminal
// protection: local-trust/single-user deployments pass; authenticated requests
// need global write or write on the bound system for run-bound surfaces.
func surfaceAccessAllowed(d *deps, r *http.Request, s *surfaces.Surface) error {
	if s == nil {
		return surfaces.Errorf("not_found", "界面不存在")
	}
	if !authenticatedSubject(r) {
		return nil
	}
	if s.Source.Run <= 0 && s.CreatedBy == "user" {
		return nil
	}
	sub := subjectFrom(r, nil)
	if restartAdminAllowed(d, sub) == nil {
		return nil
	}
	if d.o.perm != nil && strings.TrimSpace(s.Source.System) != "" {
		if d.o.perm.Check(*sub, "systems/"+s.Source.System, "read", permission.ByRole) == nil {
			return nil
		}
	}
	return surfaces.Errorf("permission_denied", "当前账号没有打开该界面的权限")
}

func surfaceListHandler(d *deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		q := r.URL.Query()
		filter := surfaces.ListFilter{Connector: q.Get("connector"), State: q.Get("state"), Kind: q.Get("kind"), SessionID: q.Get("sessionId")}
		if raw := strings.TrimSpace(q.Get("run")); raw != "" {
			if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
				filter.Run = n
			} else {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "run 必须是正整数", "code": "bad_request"})
				return
			}
		}
		rows := d.o.surfaceMgr.List(filter)
		out := make([]*surfaces.Surface, 0, len(rows))
		for _, s := range rows {
			if surfaceAccessAllowed(d, r, s) != nil {
				continue
			}
			out = append(out, surfaces.Public(s))
		}
		writeJSON(w, http.StatusOK, map[string]any{"surfaces": out, "count": len(out)})
	}
}

func surfaceGetHandler(d *deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.PathValue("id")
		s, err := d.o.surfaceMgr.Get(id)
		if err != nil {
			writeSurfaceError(w, err)
			return
		}
		if err := surfaceAccessAllowed(d, r, s); err != nil {
			writeSurfaceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, surfaces.Public(s))
	}
}

func surfaceAttachHandler(d *deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.PathValue("id")
		s, err := d.o.surfaceMgr.Get(id)
		if err != nil {
			writeSurfaceError(w, err)
			return
		}
		if err := surfaceAccessAllowed(d, r, s); err != nil {
			writeSurfaceError(w, err)
			return
		}
		var body struct {
			Mode string `json:"mode"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body)
		}
		if s.Kind != surfaces.KindLink {
			ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
			err := d.o.surfaceBridge.EnsureOpen(ctx, id)
			cancel()
			if err != nil {
				writeSurfaceError(w, err)
				return
			}
		}
		actor, _ := surfaceActor(r)
		res, err := d.o.surfaceMgr.Attach(id, actor, body.Mode)
		if err != nil {
			writeSurfaceError(w, err)
			return
		}
		if cur, e := d.o.surfaceMgr.Get(id); e == nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"surfaceId": res.SurfaceID, "kind": res.Kind, "renderer": res.Renderer,
				"ticket": res.Ticket, "streamPath": res.StreamPath, "proxyPath": res.ProxyPath,
				"expiresAt": res.ExpiresAt, "mode": res.Mode,
				"capabilities": res.Capabilities, "control": res.Control, "policy": res.Policy,
				"surface": surfaces.Public(cur),
			})
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

func surfaceTerminalStreamHandler(d *deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.PathValue("id")
		ticket := strings.TrimSpace(r.URL.Query().Get("ticket"))
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			writeJSON(w, http.StatusOK, map[string]string{"surfaceId": id})
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		ws.SetReadLimit(64 << 10)
		defer ws.CloseNow()
		ctx, cancel := context.WithTimeout(r.Context(), 31*time.Minute)
		defer cancel()
		cols, _ := strconv.Atoi(r.URL.Query().Get("cols"))
		rows, _ := strconv.Atoi(r.URL.Query().Get("rows"))
		sess, err := d.o.surfaceBridge.OpenTerminal(ctx, id, ticket, cols, rows)
		if err != nil {
			_, se := surfaceErrStatus(err)
			_ = ws.Close(websocket.StatusPolicyViolation, truncateReason(err.Error(), se))
			return
		}
		defer sess.Close()
		readErr := make(chan error, 1)
		go func() {
			for {
				typ, data, err := ws.Read(ctx)
				if err != nil {
					readErr <- err
					return
				}
				switch typ {
				case websocket.MessageBinary:
					if werr := sess.Write(data); werr != nil && !errors.Is(werr, surfacebridge.ErrReadOnly) {
						readErr <- werr
						return
					}
				case websocket.MessageText:
					var ctl struct {
						Type string `json:"type"`
						Cols int    `json:"cols"`
						Rows int    `json:"rows"`
					}
					if json.Unmarshal(data, &ctl) == nil && ctl.Type == "resize" {
						_ = sess.Resize(ctl.Cols, ctl.Rows)
					}
				}
			}
		}()
		buf := make([]byte, 32*1024)
		for {
			n, rerr := sess.Read(buf)
			if n > 0 {
				if werr := ws.Write(ctx, websocket.MessageBinary, buf[:n]); werr != nil {
					_ = ws.Close(websocket.StatusNormalClosure, "closed")
					return
				}
			}
			if rerr != nil {
				_ = ws.Close(websocket.StatusNormalClosure, "terminal closed")
				return
			}
			select {
			case e := <-readErr:
				if e != nil {
					_ = ws.Close(websocket.StatusNormalClosure, "client closed")
				}
				return
			default:
			}
		}
	}
}

func truncateReason(msg, code string) string {
	if code != "" && code != "internal" {
		if len(msg) > 120 {
			msg = msg[:120]
		}
		return code + ": " + msg
	}
	if len(msg) > 123 {
		return msg[:123]
	}
	return msg
}

func surfaceTicketCookieName(id string) string { return "cored_surf_ticket_" + id }
func surfaceForwardCookiePrefix(id string) string {
	return "cored_surface_" + id + "_"
}

func surfaceProxyHandler(d *deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.PathValue("id")
		ticket := strings.TrimSpace(r.URL.Query().Get("ticket"))
		if ticket != "" {
			http.SetCookie(w, &http.Cookie{
				Name: surfaceTicketCookieName(id), Value: ticket,
				Path: "/v1/surfaces/" + id + "/proxy/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
				MaxAge: 3600,
			})
		} else if c, err := r.Cookie(surfaceTicketCookieName(id)); err == nil {
			ticket = strings.TrimSpace(c.Value)
		}
		if ticket == "" {
			writeSurfaceError(w, surfaces.Errorf("permission_denied", "缺少界面票据"))
			return
		}
		prefix := "/v1/surfaces/" + id + "/proxy"
		rest := strings.TrimPrefix(r.URL.Path, prefix)
		if rest == "" {
			rest = "/"
		}
		q := r.URL.Query()
		q.Del("ticket")
		path := rest
		if enc := q.Encode(); enc != "" {
			path += "?" + enc
		}
		headers := map[string][]string{}
		for k, vs := range r.Header {
			if surfacebridge.IsHopHeader(k) || strings.EqualFold(k, "Host") || strings.EqualFold(k, "Accept-Encoding") || strings.EqualFold(k, "Cookie") {
				continue
			}
			headers[k] = append([]string(nil), vs...)
		}
		cookiePrefix := surfaceForwardCookiePrefix(id)
		var cookies []string
		for _, c := range r.Cookies() {
			if strings.HasPrefix(c.Name, cookiePrefix) {
				cookies = append(cookies, (&http.Cookie{Name: strings.TrimPrefix(c.Name, cookiePrefix), Value: c.Value}).String())
			}
		}
		if len(cookies) > 0 {
			headers["Cookie"] = []string{strings.Join(cookies, "; ")}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		resp, err := d.o.surfaceBridge.Proxy(ctx, id, ticket, surfacebridge.ProxyRequest{
			Method: r.Method, Path: path, Headers: headers, Body: r.Body,
		})
		if err != nil {
			writeSurfaceError(w, err)
			return
		}
		defer resp.Body.Close()
		dst := w.Header()
		for k, vs := range resp.Headers {
			if surfacebridge.IsHopHeader(k) || strings.EqualFold(k, "Content-Length") || strings.EqualFold(k, "X-Frame-Options") || strings.EqualFold(k, "Set-Cookie") {
				continue
			}
			for _, v := range vs {
				dst.Add(k, v)
			}
		}
		for _, line := range resp.Headers.Values("Set-Cookie") {
			c, cerr := http.ParseSetCookie(line)
			if cerr != nil {
				continue
			}
			c.Name = cookiePrefix + c.Name
			c.Domain = ""
			c.Path = "/v1/surfaces/" + id + "/proxy/"
			c.SameSite = http.SameSiteLaxMode
			if r.TLS == nil {
				c.Secure = false
			}
			dst.Add("Set-Cookie", c.String())
		}
		w.WriteHeader(resp.Status)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		buf := make([]byte, 32*1024)
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				if _, werr := w.Write(buf[:n]); werr != nil {
					return
				}
				if flusher, ok := w.(http.Flusher); ok {
					flusher.Flush()
				}
			}
			if rerr != nil {
				if rerr != io.EOF {
					log.Printf("surface proxy %s stream ended: %v", id, rerr)
				}
				return
			}
		}
	}
}

func surfaceControlHandler(d *deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.PathValue("id")
		s, err := d.o.surfaceMgr.Get(id)
		if err != nil {
			writeSurfaceError(w, err)
			return
		}
		if err := surfaceAccessAllowed(d, r, s); err != nil {
			writeSurfaceError(w, err)
			return
		}
		var body struct {
			Action string `json:"action"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体不是合法 JSON", "code": "bad_request"})
			return
		}
		actor, _ := surfaceActor(r)
		updated, err := d.o.surfaceMgr.Control(id, actor, body.Action)
		if err != nil {
			writeSurfaceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"surface": surfaces.Public(updated)})
	}
}

func surfaceCloseHandler(d *deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.PathValue("id")
		s, err := d.o.surfaceMgr.Get(id)
		if err != nil {
			writeSurfaceError(w, err)
			return
		}
		if err := surfaceAccessAllowed(d, r, s); err != nil {
			writeSurfaceError(w, err)
			return
		}
		actor, _ := surfaceActor(r)
		if err := d.o.surfaceMgr.Close(id, actor); err != nil {
			writeSurfaceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "surfaceId": id})
	}
}

func surfaceOpenTargetHandler(d *deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		s, err := d.o.surfaceMgr.Get(id)
		if err != nil {
			writeSurfaceError(w, err)
			return
		}
		if err := surfaceAccessAllowed(d, r, s); err != nil {
			writeSurfaceError(w, err)
			return
		}
		target, err := d.o.surfaceMgr.OpenTarget(id)
		if err != nil {
			writeSurfaceError(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(w, r, target, http.StatusFound)
	}
}

func surfaceHostTokenOK(r *http.Request, want string) bool {
	if want == "" {
		return false
	}
	got := ""
	if h := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(h), "bearer ") {
		got = strings.TrimSpace(h[len("Bearer "):])
	}
	if got == "" {
		got = strings.TrimSpace(r.Header.Get("X-Core-Surface-Token"))
	}
	if got == "" || len(got) != len(want) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func surfaceRequestHandler(d *deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !surfaceHostTokenOK(r, d.o.surfaceHostToken) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "surface host 凭据缺失或不匹配", "code": "permission_denied"})
			return
		}
		var body struct {
			Kind         string          `json:"kind"`
			Adapter      string          `json:"adapter"`
			Title        string          `json:"title"`
			Hint         string          `json:"hint"`
			Purpose      string          `json:"purpose"`
			Connector    string          `json:"connector"`
			Provider     string          `json:"provider"`
			TrustLevel   string          `json:"trustLevel"`
			Run          int64           `json:"run"`
			Workflow     string          `json:"workflow"`
			Node         string          `json:"node"`
			Attempt      string          `json:"attempt"`
			SessionID    string          `json:"sessionId"`
			System       string          `json:"system"`
			CreatedBy    string          `json:"createdBy"`
			Key          string          `json:"key"`
			Interactive  *bool           `json:"interactive"`
			UserOnly     bool            `json:"userOnly"`
			Persistent   bool            `json:"persistent"`
			Request      json.RawMessage `json:"request"`
			Target       string          `json:"target"`
			Meta         map[string]any  `json:"meta"`
			ExpiresInSec int             `json:"expiresInSeconds"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体不是合法 JSON", "code": "bad_request"})
			return
		}
		req := surfaces.Request{
			Kind: body.Kind, Adapter: body.Adapter, Title: body.Title, Hint: body.Hint,
			Purpose: body.Purpose, Connector: body.Connector, Provider: body.Provider,
			TrustLevel: body.TrustLevel, Run: body.Run, Workflow: body.Workflow, Node: body.Node,
			Attempt: body.Attempt, SessionID: body.SessionID, System: body.System,
			CreatedBy: body.CreatedBy, Key: body.Key, Interactive: body.Interactive,
			UserOnly: body.UserOnly, Persistent: body.Persistent, Request: body.Request,
			Target: body.Target, Meta: body.Meta,
		}
		if body.ExpiresInSec > 0 {
			req.ExpiresIn = time.Duration(body.ExpiresInSec) * time.Second
		}
		if req.CreatedBy == "" {
			req.CreatedBy = "connector"
		}
		s, err := d.o.surfaceMgr.Request(r.Context(), req)
		if err != nil {
			writeSurfaceError(w, err)
			return
		}
		if d.o.chat != nil && strings.TrimSpace(body.SessionID) != "" {
			summary := s.Hint
			if summary == "" {
				summary = s.Purpose
			}
			d.o.chat.AppendSurfaceCard(strings.TrimSpace(body.SessionID), map[string]any{
				"kind": "surface", "ref": s.ID, "title": s.Title, "summary": summary, "state": s.State,
			})
		}
		if s.Kind != surfaces.KindLink && s.State == surfaces.StateRequested {
			go func(id string) {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				_ = d.o.surfaceBridge.EnsureOpen(ctx, id)
			}(s.ID)
		}
		writeJSON(w, http.StatusCreated, map[string]any{"surface": surfaces.Public(s)})
	}
}

func surfaceHostRegisterHandler(d *deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !surfaceHostTokenOK(r, d.o.surfaceHostToken) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "surface host 凭据缺失或不匹配", "code": "permission_denied"})
			return
		}
		var body struct {
			Connector string `json:"connector"`
			Provider  string `json:"provider"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求体不是合法 JSON", "code": "bad_request"})
			return
		}
		hostID, err := d.o.surfaceBridge.RegisterHost(body.Connector, body.Provider)
		if err != nil {
			writeSurfaceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"hostId": hostID, "connectPath": "/v1/surface-hosts/" + hostID + "/connect",
		})
	}
}

func surfaceHostConnectHandler(d *deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !surfaceHostTokenOK(r, d.o.surfaceHostToken) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "surface host 凭据缺失或不匹配", "code": "permission_denied"})
			return
		}
		hostID := r.PathValue("id")
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		ws.SetReadLimit(surfacebridge.MaxFrameBytes + 64)
		defer ws.CloseNow()
		ctx := r.Context()
		err = d.o.surfaceBridge.ServeHost(ctx, hostID, surfacebridge.NewWSFrameConn(ws))
		if err != nil {
			log.Printf("surface host %s disconnected: %v", hostID, err)
		}
	}
}
