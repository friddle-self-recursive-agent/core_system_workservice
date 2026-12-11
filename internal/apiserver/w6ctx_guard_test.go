// w6ctx_guard_test.go —— 上下文读面 panic/装配缺口防御验收（issue #86，批次6/A）：
//
// 三态覆盖：① 空索引 200 count=0；② 正常索引 200 带真实标签
// ③ handler panic → 500 JSON + 堆栈（连接不静默断连）。另覆盖本 issue 的实测根因形态：
// 带类型 nil (*contextidx.Index)(nil) 注入——无对象源=503 诚实缺席、有对象源=兜底重建
// 真实标签（#/tags 数据链不再假空）。
package apiserver

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// w6ctxSchemeRaw 测试 scheme（含 Rule kind——与 cored 从 scheme.ListKinds() 构建索引同口径）。
const w6ctxSchemeRaw = `apiVersion: core/v1
kind: Scheme
metadata: {name: w6ctx, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Rule, builtin: true, storage: global/<name>/<name>.yaml}
  eventTypes: []
`

func w6ctxServer(t *testing.T, objects ObjectSource, face contextIdxFace) *httptest.Server {
	t.Helper()
	sch, err := scheme.Load([]byte(w6ctxSchemeRaw))
	if err != nil {
		t.Fatalf("scheme 载入失败: %v", err)
	}
	ts := httptest.NewServer(New(sch, objects, nil, nil, nil, nil, nil, nil, nil, WithContextIdx(face)))
	t.Cleanup(ts.Close)
	return ts
}

func w6ctxIndex(t *testing.T, src ObjectSource) *contextidx.Index {
	t.Helper()
	ix := contextidx.New(src, func() []string { return []string{"Rule"} })
	if err := ix.Build(context.Background()); err != nil {
		t.Fatalf("索引构建失败: %v", err)
	}
	return ix
}

// w6ctxPanicFace 方法一律 panic（模拟运行实例坏装配/内部 nil 解引用/并发 map 写）。
type w6ctxPanicFace struct{}

func (w6ctxPanicFace) Project(string, string) []contextidx.DocView { panic("w6ctx boom") }
func (w6ctxPanicFace) Find(contextidx.FindQuery) []contextidx.Hit  { panic("w6ctx boom") }
func (w6ctxPanicFace) RelevanceByKey(string, string) (contextidx.RelevanceReport, error) {
	panic("w6ctx boom")
}
func (w6ctxPanicFace) Trace(string, string, string) (contextidx.TraceReport, bool) {
	panic("w6ctx boom")
}
func (w6ctxPanicFace) DocChain(string) (scheme.ChainReport, bool) { panic("w6ctx boom") }

// ① 空库：索引在册但零文档 → 200 count=0 docs=[]。
func TestW6CtxEmptyIndexIsHonestEmpty(t *testing.T) {
	ts := w6ctxServer(t, nil, w6ctxIndex(t, &ctxFakeSrc{}))
	code, out := ctxGet(t, ts.URL+"/v1/context/index")
	if code != http.StatusOK {
		t.Fatalf("空索引应 200，得 %d：%v", code, out)
	}
	if n, ok := out["count"].(float64); !ok || int(n) != 0 {
		t.Fatalf("空索引 count 应 0，得 %v", out["count"])
	}
	if docs, ok := out["docs"].([]any); !ok || len(docs) != 0 {
		t.Fatalf("空索引 docs 应空数组，得 %v", out["docs"])
	}
}

// ② 正常：索引有标签文档 → 200 且标签词形回到 /v1/context/index 投影（#/tags 权威源）。
func TestW6CtxNormalIndexCarriesTags(t *testing.T) {
	ts := w6ctxServer(t, nil, w6ctxIndex(t, ctxFixture()))
	code, out := ctxGet(t, ts.URL+"/v1/context/index")
	if code != http.StatusOK {
		t.Fatalf("正常索引应 200，得 %d：%v", code, out)
	}
	if n, ok := out["count"].(float64); !ok || int(n) != 6 {
		t.Fatalf("正常索引 count 应 6，得 %v", out["count"])
	}
	code, out = ctxGet(t, ts.URL+"/v1/context/index?tagType=domain")
	if code != http.StatusOK {
		t.Fatalf("tagType 过滤应 200，得 %d", code)
	}
	docs, _ := out["docs"].([]any)
	if len(docs) != 1 {
		t.Fatalf("tagType=domain 应 1 行，得 %v", out["docs"])
	}
	row, _ := docs[0].(map[string]any)
	tags, _ := row["tags"].([]any)
	found := false
	for _, tag := range tags {
		if tag == "domain:notify" {
			found = true
		}
	}
	if !found {
		t.Fatalf("索引投影应带 domain:notify 标签词形，得 %v", tags)
	}
}

// ③ panic 兜底：四条读面路由全部 500 JSON（可解析、连接未断），堆栈落日志。
func TestW6CtxPanicBecomesExplicit500(t *testing.T) {
	prev := log.Writer()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })

	ts := w6ctxServer(t, nil, w6ctxPanicFace{})
	for _, path := range []string{
		"/v1/context/index",
		"/v1/context/find?q=design",
		"/v1/context/relevance?a=Rule/core_system/design-doc&b=Rule/core_system/impl-a",
		"/v1/trace/Rule/core_system/design-doc",
	} {
		code, out := ctxGet(t, ts.URL+path)
		if code != http.StatusInternalServerError {
			t.Fatalf("%s panic 应 500（显式错误非静默断连），得 %d：%v", path, code, out)
		}
		msg, ok := out["error"].(string)
		if !ok || !strings.Contains(msg, "w6ctx boom") {
			t.Fatalf("%s 500 载荷应带 panic 详情，得 %v", path, out)
		}
	}
	if !strings.Contains(buf.String(), "w6ctx boom") || !strings.Contains(buf.String(), "goroutine") {
		t.Fatalf("panic 堆栈应落日志，实得：%s", buf.String())
	}
}

// 根因形态①：带类型 nil 注入且文档库未装配 → 503（不是 panic 断连、不是假空态）。
func TestW6CtxTypedNilWithoutObjectsIsUnavailable(t *testing.T) {
	var nilIx *contextidx.Index
	ts := w6ctxServer(t, nil, nilIx)
	for _, path := range []string{
		"/v1/context/index",
		"/v1/sessions/abc/context",
	} {
		code, out := ctxGet(t, ts.URL+path)
		if code != http.StatusServiceUnavailable {
			t.Fatalf("%s 带类型 nil 应 503，得 %d：%v", path, code, out)
		}
		if _, ok := out["error"].(string); !ok {
			t.Fatalf("%s 503 应显式 error，得 %v", path, out)
		}
	}
}

// 根因形态②：带类型 nil 注入但文档库已挂载 → 兜底重建权威索引，#/tags 拿到真实标签词形。
func TestW6CtxTypedNilFallbackRestoresTags(t *testing.T) {
	var nilIx *contextidx.Index
	ts := w6ctxServer(t, ctxFixture(), nilIx)
	code, out := ctxGet(t, ts.URL+"/v1/context/index")
	if code != http.StatusOK {
		t.Fatalf("兜底重建应 200，得 %d：%v", code, out)
	}
	if n, ok := out["count"].(float64); !ok || int(n) != 6 {
		t.Fatalf("兜底重建 count 应 6（DB 有文档不假空），得 %v", out["count"])
	}
	code, out = ctxGet(t, ts.URL+"/v1/context/index?tagType=domain")
	if code != http.StatusOK {
		t.Fatalf("兜底重建 tagType 过滤应 200，得 %d", code)
	}
	docs, _ := out["docs"].([]any)
	if len(docs) != 1 {
		t.Fatalf("兜底重建 tagType=domain 应 1 行，得 %v", out["docs"])
	}
}
