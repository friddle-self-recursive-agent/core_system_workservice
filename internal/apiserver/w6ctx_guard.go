// w6ctx_guard.go —— 上下文读面 panic 兜底（issue #86，批次6/A）：
//
// 运行实例曾出现 GET /v1/context/index|find|trace 稳定 http=000（连接建立后零响应），
// 而 /healthz、/v1/objects 正常。探针证明 contextidx 算法/数据健康，故障限定在读面装配态：
// 注入 contextIdxFace 的若是有类型的 nil 指针（如 (*contextidx.Index)(nil)），
// `ctxIdx == nil` 判定为假，方法调用即 nil 解引用 panic；net/http 默认 recovery
// 直接关连接，堆栈不落日志——前端拿到空响应后渲染成「还没有标签」的假空态。
//
// 本文件提供两道防御：
//  1. w6ctxFaceUsable：把「带类型的 nil」识别为缺席（与真 nil 同口径 503）；
//  2. w6ctxGuard：handler 级 recover，panic → 500 JSON + stderr 堆栈（显式错误不静默断连）。
package apiserver

import (
	"fmt"
	"log"
	"net/http"
	"reflect"
	"runtime/debug"
)

// w6ctxFaceUsable 注入面可用性判定：nil 接口、带类型的 nil 指针/映射/切片/函数/通道
// 一律视为缺席。Go 接口比较只判动态类型——带类型的 nil 指针 != nil，直接调方法会 panic。
func w6ctxFaceUsable(f contextIdxFace) bool {
	if f == nil {
		return false
	}
	v := reflect.ValueOf(f)
	switch v.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface, reflect.Func, reflect.Chan:
		return !v.IsNil()
	default:
		return true
	}
}

// w6ctxGuard 把读面 handler 包进 recover 兜底：panic 打堆栈、返回 500 JSON，
// 不再让 net/http recovery 关连接制造「空响应/假空态」。若 panic 发生在响应已
// 提交之后，只能记日志（避免二次 WriteHeader 破坏已发出的报文）。
func w6ctxGuard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tracked := &w6ctxTrackedWriter{ResponseWriter: w}
		defer func() {
			if v := recover(); v != nil {
				log.Printf("apiserver: 上下文读面 panic 已恢复（%s %s）: %v\n%s",
					r.Method, r.URL.Path, v, debug.Stack())
				if tracked.wrote {
					return
				}
				writeJSON(w, http.StatusInternalServerError, map[string]any{
					"error": fmt.Sprintf("上下文索引读面内部错误（panic 已恢复）: %v", v),
				})
			}
		}()
		next(tracked, r)
	}
}

// w6ctxTrackedWriter 记录响应是否已开始写出（panic 兜底避免二次写状态码）。
type w6ctxTrackedWriter struct {
	http.ResponseWriter
	wrote bool
}

func (w *w6ctxTrackedWriter) WriteHeader(code int) {
	w.wrote = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *w6ctxTrackedWriter) Write(p []byte) (int, error) {
	w.wrote = true
	return w.ResponseWriter.Write(p)
}
