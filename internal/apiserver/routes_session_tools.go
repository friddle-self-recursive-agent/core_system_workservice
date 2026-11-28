// routes_session_tools.go —— 会话工具面注入/闸口 API（session.md §1/§3；issue #51 缺口 1）。
//
//	GET  /v1/session-tools?profile=chat|headless   权限档可见工具清单（注入面；chat=零执行）
//	POST /v1/session-tools/gate                    批量过闸（op 名 → allowed/denied）
//
// 全部读态、无副作用、与 deps 零耦合——目录与判定由 sessiontools 包单一真相源提供，
// 注入面展示的清单与闸门过的是同一份目录（杜绝「展示只读、实际可执行的双源漂移」）。
package apiserver

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessiontools"
)

func registerSessionToolRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/session-tools", func(w http.ResponseWriter, r *http.Request) {
		profile := sessiontools.Profile(r.URL.Query().Get("profile"))
		if profile == "" {
			profile = sessiontools.ProfileChat // 缺省=chat（fail-closed：不默认放大到执行档）
		}
		if !sessiontools.ValidProfile(profile) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "未知 profile（合法值: chat|headless）"})
			return
		}
		tools := sessiontools.VisibleTools(profile)
		writeJSON(w, http.StatusOK, map[string]any{
			"profile": profile, "count": len(tools), "tools": tools,
			"execOps":  execOpNames(tools),
			"note":     "分界由 profile 权限档机械强制（非提示词）：chat 档零执行 ops；执行类只在 workflow headless agent 节点",
		})
	})
	mux.HandleFunc("POST /v1/session-tools/gate", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Profile sessiontools.Profile `json:"profile"`
			Tools   []string             `json:"tools"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不可解析: " + err.Error()})
			return
		}
		if !sessiontools.ValidProfile(req.Profile) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "未知 profile（合法值: chat|headless）"})
			return
		}
		gate := sessiontools.Gate(req.Profile, req.Tools)
		writeJSON(w, http.StatusOK, map[string]any{"profile": req.Profile,
			"allowed": gate.Allowed, "denied": gate.Denied, "ok": gate.OK})
	})
}

// execOpNames 工具清单中执行类 op 名投影（判据探针：chat 档恒空数组）。
func execOpNames(tools []sessiontools.Tool) []string {
	out := []string{}
	for _, t := range tools {
		if t.Kind == sessiontools.KindExec {
			out = append(out, t.Name)
		}
	}
	return out
}
