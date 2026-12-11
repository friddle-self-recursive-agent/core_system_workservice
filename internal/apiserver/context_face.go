// context_face.go —— 上下文读面四路由（v0.65 context P0 数据面 + trace 1:N 追踪）：
//
//	GET /v1/context/index?scope=&tagType=   索引投影（DocIndex 读侧派生）
//	GET /v1/context/find?q=&tags=&k=        TopK 相关性检索（query-doc 由 q/tags 虚构）
//	GET /v1/context/relevance?a=&b=         全局相关性调试面（B2 判据落点）
//	GET /v1/trace/{kind}/{scope}/{name}     trace 双向聚合（R-DOC-9 / B11）
//
// 设计依据：concepts/context.md（0–100 全局相关性/按 Tag 分片）、rule_doc.md R-DOC-9、
// acceptance/bugs/bug.md B2/B5/B11。数据面=contextidx.Index 内存索引（读侧派生，
// 零 DocType、零落库、零写路径）；face 缺席=503 防御面；旧构建（路由未注册）经兜底
// handler 405=代际判别器（/v1/attention 行文风格）。
package apiserver

import (
	"net/http"
	"os"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// contextIdxFace 上下文索引读面口面（contextidx.Index 满足；接口化便于测试注入假索引）。
type contextIdxFace interface {
	Project(scope, tagType string) []contextidx.DocView
	Find(q contextidx.FindQuery) []contextidx.Hit
	RelevanceByKey(a, b string) (contextidx.RelevanceReport, error)
	Trace(kind, scope, name string) (contextidx.TraceReport, bool)
	DocChain(kind string) (scheme.ChainReport, bool)
}

var _ contextIdxFace = (*contextidx.Index)(nil)

// chainMaxContent 单链点开预载正文上限（P1 详情页「点开必真开」——超限截断注记，不静默）。
const chainMaxContent = 256 * 1024

// registerContextRoutes 上下文读面路由注册（face 可为 nil=缺席，handler 内恒 503；
// 注入带类型 nil 或装配缺口走 w6ctxResolveFace 兜底，panic 一律经 w6ctxGuard 转 500）。
func registerContextRoutes(d *deps, mux *http.ServeMux) {
	ctxIdx := w6ctxResolveFace(d)
	// 索引投影面：GET /v1/context/index?scope=&tagType= → {count, docs:[{kind,scope,name,
	// title,importance,tags[],stale?}]}。scope=前缀同域过滤（段边界）；tagType=该类型有打标的
	// 条目；stale=trace 派生过期（下游设计 rv 推进——B11 读侧词形，零写路径）。
	mux.HandleFunc("GET /v1/context/index", w6ctxGuard(func(w http.ResponseWriter, r *http.Request) {
		if !w6ctxFaceUsable(ctxIdx) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "上下文索引面未接线（contextidx 未装配——读侧派生面缺席）"})
			return
		}
		docs := ctxIdx.Project(r.URL.Query().Get("scope"), r.URL.Query().Get("tagType"))
		writeJSON(w, http.StatusOK, map[string]any{"count": len(docs), "docs": docs})
	}))
	// TopK 检索面：GET /v1/context/find?q=&tags=&k= → {count, hits:[{kind,scope,name,score,
	// relevance:{tag,aff,kw,scope},why}]}。query-doc 由 q/tags 输入虚构（与在册对象同公式）；
	// tags 词形=逗号分隔 "tagType:tag" 或裸 "tag"；k 缺省 10、>50 收敛 50（防拖库同口径）；
	// score 一律 0–100 一位小数（B2 标度词形）。
	mux.HandleFunc("GET /v1/context/find", w6ctxGuard(func(w http.ResponseWriter, r *http.Request) {
		if !w6ctxFaceUsable(ctxIdx) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "上下文索引面未接线（contextidx 未装配——读侧派生面缺席）"})
			return
		}
		q := r.URL.Query()
		var tags []string
		for _, t := range strings.Split(q.Get("tags"), ",") {
			if t = strings.TrimSpace(t); t != "" {
				tags = append(tags, t)
			}
		}
		k := atoiDefault(q.Get("k"), 10)
		if k > 50 {
			k = 50
		}
		hits := ctxIdx.Find(contextidx.FindQuery{Q: q.Get("q"), Tags: tags, K: k})
		// 命中行扁平投影（kind/scope/name/score/relevance/why——载荷词形与对象面同构）。
		rows := make([]map[string]any, 0, len(hits))
		for _, h := range hits {
			rows = append(rows, map[string]any{
				"kind": h.Doc.Kind, "scope": h.Doc.Scope, "name": h.Doc.Name,
				"score": h.Score, "relevance": h.Relevance, "why": h.Why,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"count": len(rows), "hits": rows})
	}))
	// 相关性调试面：GET /v1/context/relevance?a=&b=（kind/scope/name 词形）→ {a,b,score,
	// breakdown:{tag,aff,kw,scope}}。参数不全=400；任一对象不在索引=404（与 objects 面缺席
	// 分立同口径——）。
	mux.HandleFunc("GET /v1/context/relevance", w6ctxGuard(func(w http.ResponseWriter, r *http.Request) {
		if !w6ctxFaceUsable(ctxIdx) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "上下文索引面未接线（contextidx 未装配——读侧派生面缺席）"})
			return
		}
		a, b := r.URL.Query().Get("a"), r.URL.Query().Get("b")
		if a == "" || b == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺 a/b 查询参数（词形 kind/scope/name）"})
			return
		}
		rep, err := ctxIdx.RelevanceByKey(a, b)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, rep)
	}))
	// trace 双向聚合面：GET /v1/trace/{kind}/{scope}/{name} → {kind,scope,name,implements:[],
	// implemented_by:[], verified_by:[]}（R-DOC-9 1:N 双向追踪；stale=designRev<上游现 rv 的
	// 读侧派生——设计更新自动标下游过期，零写路径）。路径手工解析（scope 允许多段）；
	// 文档无 trace 段=空聚合 200 不 404；对象不在索引=404。
	mux.HandleFunc("GET /v1/trace/", w6ctxGuard(func(w http.ResponseWriter, r *http.Request) {
		if !w6ctxFaceUsable(ctxIdx) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "上下文索引面未接线（contextidx 未装配——读侧派生面缺席）"})
			return
		}
		segs := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/trace/"), "/")
		if len(segs) < 3 || segs[0] == "" || segs[len(segs)-1] == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "trace 键不全（词形 /v1/trace/{kind}/{scope}/{name}）"})
			return
		}
		kind := segs[0]
		name := segs[len(segs)-1]
		scope := strings.Join(segs[1:len(segs)-1], "/")
		rep, ok := ctxIdx.Trace(kind, scope, name)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "对象不在索引（trace 只对在册对象聚合）",
				"obj": kind + "/" + scope + "/" + name})
			return
		}
		writeJSON(w, http.StatusOK, rep)
	}))
	// docChain 上游链面（R-TYPE-4 / scheme v2.1 P1「链路先行」）：GET /v1/docchain/{kind} →
	// ChainReport（五行固定序，断裂行 broken=true——警告态不阻断）。在场链附 content 预载
	// （console 详情页「上游链」点开即真开——#10 反例：点击必须能真正打开）；kind 无 bundle
	// 声明上游链=404 诚实缺席（不造空链）。
	mux.HandleFunc("GET /v1/docchain/", w6ctxGuard(func(w http.ResponseWriter, r *http.Request) {
		if !w6ctxFaceUsable(ctxIdx) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "上下文索引面未接线（contextidx 未装配——读侧派生面缺席）"})
			return
		}
		kind := strings.TrimPrefix(r.URL.Path, "/v1/docchain/")
		if kind == "" || strings.Contains(kind, "/") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "词形 /v1/docchain/{kind}"})
			return
		}
		rep, ok := ctxIdx.DocChain(kind)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "该 kind 无 Scheme bundle 声明上游链（缺席≠断裂——链未声明）", "kind": kind})
			return
		}
		// 链行投影 + 在场链正文预载（截断注记诚实降级——不把大文件冒充全文）。
		links := make([]map[string]any, 0, len(rep.Links))
		for _, l := range rep.Links {
			row := map[string]any{"role": l.Role, "field": l.Field, "pointer": l.Pointer,
				"declared": l.Declared, "present": l.Present, "target": l.Target,
				"broken": l.Broken, "note": l.Note}
			if l.Present && l.Target != "" {
				if b, err := os.ReadFile(l.Target); err == nil {
					if len(b) > chainMaxContent {
						row["content"] = string(b[:chainMaxContent])
						row["contentTruncated"] = true
					} else {
						row["content"] = string(b)
					}
				}
			}
			links = append(links, row)
		}
		writeJSON(w, http.StatusOK, map[string]any{"kind": rep.Kind, "bundle": rep.Bundle,
			"declared": rep.Declared, "links": links,
			"brokenCount": len(rep.Broken)})
	}))
}
