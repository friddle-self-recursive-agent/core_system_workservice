// routes_usage.go —— devops usage plugin（issue #202）读面与开关镜像。
//
// 四条最小路由：
//   GET  /v1/usage/status           声明终稿准入结果 + 只读 op + 开关现值（V4 可读面）
//   GET  /v1/usage/session?ref=...   单会话 usage（关=off 零出网；缺锚=empty 诚实空态）
//   GET  /v1/usage/summary           窗口汇总 session-summary（#214 会话统计视图；关=off 零出网）
//   POST /v1/usage/toggle           `[开启 usage 追踪]` 一次 Apply 的运行镜像翻转
//
// 全程零 magpie 写 op、零探测请求、零明文 token；出网闸统一收口在
// usageplugin.Plugin.ShouldFetch——关态本文件不触任何连接器。
package apiserver

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usageplugin"
)

const usageToggleBodyMax = 1 << 12

// defaultUsagePlugin 装配未显式注入时的缺省实例（关、零连接器、零网络）——
// 保证「缺省关」不依赖装配层是否传 option。
var defaultUsagePlugin = usageplugin.New(nil)

// usagePluginOf 取运行期 plugin（nil=缺省实例）。
func usagePluginOf(d *deps) *usageplugin.Plugin {
	if d != nil && d.o != nil && d.o.usage != nil {
		return d.o.usage
	}
	return defaultUsagePlugin
}

// registerUsageRoutes 注册 usage plugin 面（server.go New 内装配）。
func registerUsageRoutes(d *deps, mux *http.ServeMux) {
	p := usagePluginOf(d)
	mux.HandleFunc("GET /v1/usage/status", func(w http.ResponseWriter, _ *http.Request) {
		decl, err := usageplugin.ValidateDeclaration()
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": "connectops-magpie 声明准入失败: " + err.Error(),
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"page":            usageplugin.PageID,
			"defaultOn":       false,
			"enabled":         p.Enabled(),
			"connector":       usageplugin.ConnectorName,
			"workservice":     decl.Spec.Workservice,
			"workflow":        decl.Spec.Workflow,
			"mode":            decl.Spec.Mode,
			"trustLevel":      decl.Spec.TrustLevel,
			"provider":        decl.Spec.Provider,
			"ops":             usageplugin.Ops,
			"tokenEnv":        usageplugin.TokenEnv,
			"schemeAdmission": "green",
		})
	})
	mux.HandleFunc("GET /v1/usage/session", func(w http.ResponseWriter, r *http.Request) {
		ref := strings.TrimSpace(r.URL.Query().Get("ref"))
		if ref == "" {
			ref = strings.TrimSpace(r.URL.Query().Get("sessionId"))
		}
		state, stats, reason := usagepluginRead(p, r, ref)
		row := map[string]any{"state": state}
		if reason != "" {
			row["reason"] = reason
		}
		if stats != nil {
			row["usage"] = stats
		}
		writeJSON(w, http.StatusOK, row)
	})
	mux.HandleFunc("GET /v1/usage/summary", func(w http.ResponseWriter, r *http.Request) {
		window := strings.TrimSpace(r.URL.Query().Get("window"))
		scope := strings.TrimSpace(r.URL.Query().Get("scope"))
		state, summary, reason := usagepluginSummary(p, r, window, scope)
		row := map[string]any{"state": state}
		if reason != "" {
			row["reason"] = reason
		}
		if summary != nil {
			row["summary"] = summary
		}
		writeJSON(w, http.StatusOK, row)
	})
	mux.HandleFunc("POST /v1/usage/toggle", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Enabled bool `json:"enabled"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, usageToggleBodyMax)).Decode(&body); err != nil && err != io.EOF {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "toggle 载荷不可解析: " + err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"page":    usageplugin.PageID,
			"enabled": p.SetEnabled(body.Enabled),
		})
	})
}

// usagepluginRead 保留 seam 便于单测注入 ctx（当前直连 plugin 读面，零出网闸在 plugin 内）。
func usagepluginRead(p *usageplugin.Plugin, r *http.Request, ref string) (string, *usageplugin.UsageStats, string) {
	return p.ReadUsage(r.Context(), ref)
}

// usagepluginSummary 保留 seam 便于单测注入 ctx（session-summary 只读面，闸在 plugin 内）。
func usagepluginSummary(p *usageplugin.Plugin, r *http.Request, window, scope string) (string, *usageplugin.SummaryStats, string) {
	return p.ReadSummary(r.Context(), window, scope)
}

// usagePluginSnapshot 首屏快照投影（恒在场，前端据此判定缺省关；不携带任何 token 值）。
func usagePluginSnapshot(p *usageplugin.Plugin) map[string]any {
	return map[string]any{
		"page":      usageplugin.PageID,
		"defaultOn": false,
		"enabled":   p.Enabled(),
		"connector": usageplugin.ConnectorName,
		"ops":       usageplugin.Ops,
	}
}
