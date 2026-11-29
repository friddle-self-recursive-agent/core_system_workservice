// w7ref_routes.go —— issue #101 ref 只读 HTTP 投影面（零写路径）。
//
// 端点（均为 GET，写方法落既有兜底 405）：
//
//	GET /v1/refs                        全量索引（?id= / ?type= 过滤；type=gh.issue 等规范化词形）
//	GET /v1/refs/apply?kind=&scope=&name=&rv=&ts=   DocApplied 下钻：apply_log 行 + doc_history rev
//
// 接线说明：受本批次文件互斥约束（只新增 w7ref_* 文件，不改 server.go / routes_*.go），
// 本文件提供 RegisterW7RefRoutes(d, mux) 供装配层一行接线；未接线时端点经既有兜底返回 405，
// 不会误伤任何既有路由。前端 ref 面板在接线前也只消费既有 /v1/history、/v1/doc-history、
// /v1/events、/v1/event 读面，功能不依赖新路由。
package apiserver

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"time"
)

// RegisterW7RefRoutes 装配层接线口（一行：RegisterW7RefRoutes(d, mux)）。
// 传出的 deps 保持私有类型——只在 apiserver 包内/装配处使用，外部无需感知。
func RegisterW7RefRoutes(d *deps, mux *http.ServeMux) { registerW7RefRoutes(d, mux) }

func registerW7RefRoutes(d *deps, mux *http.ServeMux) {
	// ref 索引读面：对象库缺席=503（不冒充空索引）；单 face 缺席=该 leg 诚实空。
	mux.HandleFunc("GET /v1/refs", func(w http.ResponseWriter, r *http.Request) {
		if d == nil || d.objects == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "对象库未装配（ref 索引缺权威来源）"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		ix, err := w7refBuildIndex(ctx, d.sch, d.objects, d.o.applyLog, d.o.eventLog, d.runs)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if id := r.URL.Query().Get("id"); id != "" {
			e, ok := ix.ByID[id]
			if !ok {
				writeJSON(w, http.StatusNotFound, map[string]any{"error": "ref id 不在索引", "id": id})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"id": id, "entry": e})
			return
		}
		if typ := r.URL.Query().Get("type"); typ != "" {
			want := w7refCanonicalType(typ)
			out := []*W7RefEntry{}
			for _, id := range sortedRefIDs(ix) {
				e := ix.ByID[id]
				if w7refCanonicalType(e.Ref.Type) == want {
					out = append(out, e)
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{"count": len(out), "type": want, "entries": out})
			return
		}
		writeJSON(w, http.StatusOK, ix.Payload())
	})
	// DocApplied 下钻读面：rv/ts 双锚精确匹配一行；未命中=404（不拿相邻版本冒充）。
	mux.HandleFunc("GET /v1/refs/apply", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		obj := q.Get("obj")
		kind, scope, name := q.Get("kind"), q.Get("scope"), q.Get("name")
		if obj == "" && (kind == "" || name == "") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "下钻需 obj=kind/scope/name 或 kind+name 参数"})
			return
		}
		rv, err := strconv.ParseInt(q.Get("rv"), 10, 64)
		if err != nil || rv <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "rv 必须为正整数（乐观锁词形）"})
			return
		}
		if d == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "读面未装配"})
			return
		}
		var apply ApplyLogFace
		var history DocHistoryFace
		if d.o != nil {
			apply, history = d.o.applyLog, d.o.docHistory
		}
		var detail map[string]any
		var ok bool
		if obj != "" {
			detail, ok, err = w7refApplyDetailFromObj(apply, history, obj, q.Get("ts"), rv)
		} else {
			detail, ok, err = w7refApplyDetail(apply, history, kind, scope, name, q.Get("ts"), rv)
		}
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
			return
		}
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "该次 apply 不在审计账（rv/ts 未命中，不冒充相邻版本）"})
			return
		}
		writeJSON(w, http.StatusOK, detail)
	})
}

func sortedRefIDs(ix *W7RefIndex) []string {
	ids := make([]string, 0, len(ix.ByID))
	for id := range ix.ByID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
