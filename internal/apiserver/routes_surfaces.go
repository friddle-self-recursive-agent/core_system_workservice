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
	"os"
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
	mux.HandleFunc("GET /v1/surfaces/{id}/stream", surfaceStreamHandler(d))
	mux.HandleFunc("/v1/surfaces/{id}/proxy/", surfaceProxyHandler(d))
	mux.HandleFunc("/v1/surfaces/{id}/artifact/", surfaceArtifactHandler(d))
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

func surfaceStreamHandler(d *deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.PathValue("id")
		ticket := strings.TrimSpace(r.URL.Query().Get("ticket"))
		s, err := d.o.surfaceMgr.Get(id)
		if err != nil {
			writeSurfaceError(w, err)
			return
		}
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			writeJSON(w, http.StatusOK, map[string]string{"surfaceId": id, "kind": s.Kind})
			return
		}
		if s.Kind != surfaces.KindTerminal && s.Kind != surfaces.KindScreen {
			writeSurfaceError(w, surfaces.Errorf("unsupported_kind", "该界面类型不支持流式连接"))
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
		if s.Kind == surfaces.KindScreen {
			serveScreenStream(d, ws, ctx, id, ticket)
			return
		}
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

func serveScreenStream(d *deps, ws *websocket.Conn, ctx context.Context, id, ticket string) {
	sess, err := d.o.surfaceBridge.OpenScreen(ctx, id, ticket)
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
			if typ != websocket.MessageText {
				continue
			}
			var ctl struct {
				Type   string                     `json:"type"`
				Events []surfacebridge.InputEvent `json:"events"`
			}
			if err := json.Unmarshal(data, &ctl); err != nil {
				debugSurfaceInput("stream ws 文本帧不可解析: %v", err)
			} else if ctl.Type != "input" {
				debugSurfaceInput("stream ws 非输入帧 type=%q", ctl.Type)
			} else if len(ctl.Events) == 0 {
				debugSurfaceInput("stream ws 输入帧零事件")
			} else {
				if os.Getenv("CORE_DEBUG_SURFACE_INPUT") != "" {
					kinds := make([]string, 0, len(ctl.Events))
					for _, ev := range ctl.Events {
						if ev.Type == "command" {
							kinds = append(kinds, "command:"+ev.Code)
						} else {
							kinds = append(kinds, ev.Type)
						}
					}
					log.Printf("surface input ws→bridge surface=%s events=%v", id, kinds)
				}
				if serr := sess.SendInput(ctl.Events); serr != nil {
					debugSurfaceInput("SendInput 失败: %v", serr)
				}
			}
		}
	}()
	for {
		frame, rerr := sess.ReadFrame(ctx)
		if rerr != nil {
			_ = ws.Close(websocket.StatusNormalClosure, "screen closed")
			return
		}
		if werr := ws.Write(ctx, websocket.MessageBinary, frame); werr != nil {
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

// debugSurfaceInput 输入链路诊断（CORE_DEBUG_SURFACE_INPUT 开启时才可见；只记类型
// 与错误，绝不记事件载荷——凭据通道零落日志）。
func debugSurfaceInput(format string, args ...any) {
	if os.Getenv("CORE_DEBUG_SURFACE_INPUT") == "" {
		return
	}
	log.Printf("surface input: "+format, args...)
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
