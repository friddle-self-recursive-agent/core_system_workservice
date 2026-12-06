// context_cache_tune.go —— 装配包缓存相关性复用阈值读写面（2026-12-01 用户裁决「按 tag×tag
// 相关性匹配，多 tag 算整体相关性触发缓存；阈值后续由定时分析 workflow 修改」）。
//
//	GET  /v1/context/cache-tune → {threshold, cacheEntries}
//	POST /v1/context/cache-tune {threshold:int} → 热调（定时分析 workflow 的写入口）
package apiserver

import (
	"encoding/json"
	"net/http"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
)

func registerContextCacheTune(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/context/cache-tune", func(w http.ResponseWriter, r *http.Request) {
		n := 0
		contextidx.RangeCacheEntries(func() bool { n++; return true })
		// #294-4 装配命中率统计行（cacheWhy 读面——生产数据可验证 #291 根因⑤修复效果）。
		writeJSON(w, http.StatusOK, map[string]any{"threshold": contextidx.CacheThreshold(), "tuned": contextidx.CacheTuned(), "cacheEntries": n, "stats": contextidx.ContextCacheStats()})
	})
	mux.HandleFunc("POST /v1/context/cache-tune", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Threshold *int `json:"threshold"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Threshold == nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "载荷非法（期望 {threshold:int}——∈[0,100]）"})
			return
		}
		if *req.Threshold < 0 || *req.Threshold > 100 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "threshold 越界（0–100）"})
			return
		}
		contextidx.TuneCacheThreshold(*req.Threshold)
		writeJSON(w, http.StatusOK, map[string]any{"threshold": contextidx.CacheThreshold(), "tuned": contextidx.CacheTuned(), "applied": true})
	})
}
