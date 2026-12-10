// routes_authorizations.go —— T-SEC-01 同 workflow 首次授权记忆 API 面。
//
//	POST /v1/authorizations/check   {workflow, action, workflowRv} → {remembered, stale}
//	POST /v1/authorizations/grant   {workflow, action, workflowRv, grantedBy} → 记账行回执
//	POST /v1/authorizations/revoke  {workflow, action?}（action 缺席=撤全 workflow）→ {revoked}
//	DELETE /v1/authorizations/revoke 同上词位（REST 语义同 POST 体）
//
// 判定权威=GrantStore（服务端记账）；rv 漂移自动 stale（authorization_grant.go §Check）。
// TODO(T-SEC-01 遗留)：approval-gate 判定路径（internal/workflow/approval.go 派发链——
// 他人所有域）尚未接本存储：门上先 Check 后 Grant 的接线留在 workflow 域接线人手里，
// 本文件只提供存储与 HTTP 面（判定不接 = 行为零翻转，既有审批弹窗路径不变）。
package apiserver

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// WithAuthorizationGrants 注入首次授权记忆存储（nil=面缺席 503 防御面同口径）。
func WithAuthorizationGrants(s *GrantStore) Option {
	return func(o *options) { o.grants = s }
}

// grantStoreOrDeps 装配兜底：未显式注入时 New 已建默认内存表（routes 直接取用）。
func registerAuthorizationRoutes(d *deps, mux *http.ServeMux) {
	store := func() *GrantStore {
		if d.o == nil {
			return nil
		}
		return d.o.grants
	}
	decode := func(w http.ResponseWriter, r *http.Request, v any) bool {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体解析失败: " + err.Error()})
			return false
		}
		return true
	}
	mux.HandleFunc("POST /v1/authorizations/check", func(w http.ResponseWriter, r *http.Request) {
		s := store()
		if s == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "授权记忆存储未装配"})
			return
		}
		var req struct {
			Workflow   string `json:"workflow"`
			Action     string `json:"action"`
			WorkflowRv int64  `json:"workflowRv"`
		}
		if !decode(w, r, &req) {
			return
		}
		if req.Workflow == "" || req.Action == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "workflow 与 action 必填"})
			return
		}
		remembered, hit := s.Check(req.Workflow, req.Action, req.WorkflowRv)
		out := map[string]any{"remembered": remembered}
		if hit != nil {
			out["stale"] = !remembered // 命中但 rv 漂移或有效期已过=曾授权但当前不可用
			out["expired"] = hit.Expired()
			out["grant"] = hit // 含 expiresAt/grantTtl——前端可展示「这条授权还剩多久」
		}
		writeJSON(w, http.StatusOK, out)
	})
	grantHandler := func(w http.ResponseWriter, r *http.Request) {
		s := store()
		if s == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "授权记忆存储未装配"})
			return
		}
		var req struct {
			Workflow   string `json:"workflow"`
			Action     string `json:"action"`
			WorkflowRv int64  `json:"workflowRv"`
			GrantedBy  string `json:"grantedBy"`
			GrantTtl   any    `json:"grantTtl"` // 可选覆写（0/时长/-1；缺席=store 装配缺省）
			// #458 围栏三态：fence=0 ①段缺省 / 1=③档（单 workflow 收敛——scope 词形随行，
			// 域漂移=重新询问）/ 2=②档（被 system-auth 覆盖=域窄不放大）。缺席=0 旧词形零翻转。
			Fence int    `json:"fence"`
			Scope string `json:"scope"`
		}
		if !decode(w, r, &req) {
			return
		}
		if req.Workflow == "" || req.Action == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "workflow 与 action 必填"})
			return
		}
		if req.GrantedBy == "" {
			req.GrantedBy = subjectUserOf(r) // 主体头/会话注入者兜底
		}
		ttl := s.defaultTtl
		if v, ok := scheme.ParseGrantTtl(req.GrantTtl); ok {
			ttl = v // 显式覆写优先（Task/Workflow/UI 三态声明）
		}
		s.GrantWithTtl(req.Workflow, req.Action, req.WorkflowRv, ttl, req.GrantedBy)
		// #458：围栏档位/scope 随批落账（Grant 主字段外补记——同一存储零双源；
		// 旧调用零字段=0/空=①段既有行为）。
		s.Mutate(req.Workflow, req.Action, func(g *GrantRecord) { g.Fence, g.Scope = req.Fence, strings.TrimSpace(req.Scope) })
		remembered, rec := s.Check(req.Workflow, req.Action, req.WorkflowRv)
		writeJSON(w, http.StatusOK, map[string]any{"granted": true, "remembered": remembered, "grant": rec})
	}
	mux.HandleFunc("POST /v1/authorizations/grant", grantHandler)
	revokeHandler := func(w http.ResponseWriter, r *http.Request) {
		s := store()
		if s == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "授权记忆存储未装配"})
			return
		}
		var req struct {
			Workflow string `json:"workflow"`
			Action   string `json:"action"` // 缺席=撤该 workflow 全部记忆
		}
		if r.ContentLength != 0 {
			if !decode(w, r, &req) {
				return
			}
		}
		if req.Workflow == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "workflow 必填"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"revoked": s.Revoke(req.Workflow, req.Action)})
	}
	mux.HandleFunc("POST /v1/authorizations/revoke", revokeHandler)
	mux.HandleFunc("DELETE /v1/authorizations/revoke", revokeHandler)
}

// subjectUserOf 请求主体 user 词（审计落账 grantedBy 兜底；缺席=anonymous）。
func subjectUserOf(r *http.Request) string {
	if u := subjectFrom(r, nil).User; u != "" {
		return u
	}
	return "anonymous"
}
