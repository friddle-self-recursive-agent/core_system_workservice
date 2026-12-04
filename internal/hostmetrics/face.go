// face.go —— 本机资源只读面（GET /v1/host-metrics）。
//
// 归属：builtin-deploy-metric（声明在 core_system/systems/builtin/deploy-metric）。
// 口径、错误词形、单例采集器全部随模块走——通用读路由只挂一个 handler，不再散落
// 插件的业务语义（2026-12-04 用户令：功能拆解时该属于哪个模块的实现就落在哪个模块）。
//
// 单例理由：CPU/网络速率=两次采样差值，进程内必须保留上一次采样（按请求 new 一个
// 采集器会永远返回 0 速率——那是编造的「机器很闲」）。
package hostmetrics

import (
	"encoding/json"
	"net/http"
	"sync"
)

// Face 只读面（实现 http.Handler；装配层 mux.Handle("GET /v1/host-metrics", Face{})）。
type Face struct {
	once sync.Once
	c    *Collector
}

// NewFace 构造只读面（采集器首次请求时创建——未命中读面不占采样位）。
func NewFace() *Face { return &Face{} }

// ServeHTTP 采集一次并回投影；非 Linux / /proc 不可读=501 显式不可用（不编造 0）。
func (f *Face) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	f.once.Do(func() {
		if f.c == nil {
			f.c = New()
		}
	})
	snap, err := f.c.Collect()
	if err != nil {
		writeJSONFace(w, http.StatusNotImplemented, map[string]any{"error": err.Error()})
		return
	}
	writeJSONFace(w, http.StatusOK, snap)
}

// writeJSONFace 最小 JSON 回写（模块自持，不依赖 apiserver 的内部 helper——单向依赖）。
func writeJSONFace(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
