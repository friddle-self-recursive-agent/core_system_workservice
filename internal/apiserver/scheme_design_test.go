// scheme_design_test.go —— scheme 设计分面读面契约验收（issue #277 验收 1/2/3）：
// 覆盖盘点（缺哪补哪：missing+suggested / 词形约定命中 / designRef 显式优先）、单 kind 分面
// （设计态三子面+运行时态清点分立）、对象级 spec.designRef 直显（workflow 详情页直显正文）、
// kind 未注册 404、面未装配 503。
package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

const designFacetsScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml, designRef: "concepts/scheme-ref.md"}
    - {kind: Workflow, builtin: true, storage: "global/workflows/<name>.yaml",
       spec: {enabled: "?bool", designRef: "?string"}}
    - {kind: Task, builtin: true, storage: "global/tasks/<name>.yaml"}
`

// fakeObjects 分面对象假源（List 跨 scope；Get 未用即返回缺席）。
type fakeObjects struct{ objs []*repository.Object }

func (f *fakeObjects) Get(_ context.Context, _, _, _ string) (*repository.Object, error) {
	return nil, repository.ErrNotFound
}
func (f *fakeObjects) List(_ context.Context, kind, _ string) ([]*repository.Object, error) {
	var out []*repository.Object
	for _, o := range f.objs {
		if o.Kind == kind {
			out = append(out, o)
		}
	}
	return out, nil
}

// designFacetsServer 分面测试服（design repo 两文档：Workflow 约定设计文档+Task 示例）。
func designFacetsServer(t *testing.T) *httptest.Server {
	t.Helper()
	sch, err := scheme.Load([]byte(designFacetsScheme))
	if err != nil {
		t.Fatalf("载入 fixture: %v", err)
	}
	dr := designDocRepo(t, map[string]string{
		"concepts/workflow.md":                      "# Workflow 设计\n三段式说明。\n",
		"examples/task.example.md":                  "# Task 示例\nscheme 这么填：kind=Task…\n",
		"concepts/scheme-ref.md":                    "# Scheme 设计\n",
		"systems/devops/docs/night-audit-design.md": "# night-audit 设计\n",
	})
	set, err := docrepo.NewSet("core_design=" + dr)
	if err != nil {
		t.Fatal(err)
	}
	_ = &fakeObjects{objs: []*repository.Object{}}
	ts := httptest.NewServer(New(sch, nil, nil, nil, nil, nil, nil, nil, nil,
		WithDesignDocs(set)))
	t.Cleanup(ts.Close)
	return ts
}

func facetGet(t *testing.T, ts *httptest.Server, path string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	ts.Config.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	var m map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	return rec.Code, m
}

// ① 覆盖盘点：词形约定命中 + 缺哪补哪（missing 携 suggestedPath）。
func TestDesignFacetsCoverage(t *testing.T) {
	ts := designFacetsServer(t)
	code, m := facetGet(t, ts, "/v1/scheme/design-facets")
	if code != http.StatusOK {
		t.Fatalf("GET=%d body=%v", code, m)
	}
	rows, _ := m["kinds"].([]any)
	byKind := map[string]map[string]any{}
	for _, r := range rows {
		rm := r.(map[string]any)
		byKind[rm["kind"].(string)] = rm
	}
	// Workflow：concepts/workflow.md 约定命中；example 缺→missing 携建议路径。
	wf := byKind["Workflow"]
	if wf["designDoc"] == nil {
		t.Fatalf("Workflow designDoc 未命中约定词形: %v", wf)
	}
	missing, _ := wf["missing"].([]any)
	if len(missing) != 1 || missing[0].(map[string]any)["face"] != "example" {
		t.Fatalf("Workflow missing 词形不符: %v", wf["missing"])
	}
	if missing[0].(map[string]any)["suggestedPath"] != "examples/Workflow.md" {
		t.Fatalf("suggestedPath 不符: %v", missing[0])
	}
	// Task：示例 examples/task.example.md 命中；设计文档缺。
	task := byKind["Task"]
	if task["example"] == nil {
		t.Fatalf("Task example 未命中: %v", task)
	}
	if task["designDoc"] != nil {
		t.Fatalf("Task 不该有设计文档: %v", task["designDoc"])
	}
	// Scheme：designRef 显式词形直查（concepts/scheme-ref.md）。
	sc := byKind["Scheme"]
	if sc["designDoc"] == nil {
		t.Fatalf("Scheme designRef 显式词形未生效: %v", sc)
	}
	// summary 汇总与行集一致（Scheme 显式 + Workflow 约定=2；night-audit-design.md 不落任何 kind）。
	sum, _ := m["summary"].(map[string]any)
	if sum["designDocs"] != float64(2) {
		t.Fatalf("summary.designDocs=%v 期望 2", sum["designDocs"])
	}
	if sum["examples"] != float64(1) {
		t.Fatalf("summary.examples=%v 期望 1", sum["examples"])
	}
}

// ② 单 kind 分面：设计态（设计文档正文+template+example 正文）与运行时态分立。
func TestDesignFacetSingleKind(t *testing.T) {
	ts := designFacetsServer(t)
	code, m := facetGet(t, ts, "/v1/scheme/design-facets/Workflow")
	if code != http.StatusOK {
		t.Fatalf("GET=%d body=%v", code, m)
	}
	design, _ := m["design"].(map[string]any)
	if design == nil {
		t.Fatalf("design 分面缺席: %v", m)
	}
	dd, _ := design["designDoc"].(map[string]any)
	if dd == nil || dd["path"] != "concepts/workflow.md" || !strings.Contains(str(dd["content"]), "三段式") {
		t.Fatalf("设计文档正文未透出: %v", dd)
	}
	tpl, _ := design["template"].(map[string]any)
	if tpl == nil || tpl["spec"] == nil {
		t.Fatalf("template 面（KindReg spec）缺席: %v", design)
	}
	if _, hasExample := design["example"]; hasExample {
		t.Fatalf("Workflow 无示例却透出 example: %v", design)
	}
	rt, _ := m["runtime"].(map[string]any)
	if rt == nil || rt["count"] != float64(0) {
		t.Fatalf("运行时态清点缺席: %v", m["runtime"])
	}
}

// ③ 对象级 spec.designRef 直显（验收 1：workflow 详情页直显自己设计文档正文）+ 运行时清点
// （直接打 designFacetPayload 函数面——对象假源注入，免起整库）。
func TestDesignFacetObjectDesignRef(t *testing.T) {
	sch, err := scheme.Load([]byte(designFacetsScheme))
	if err != nil {
		t.Fatal(err)
	}
	dr := designDocRepo(t, map[string]string{
		"concepts/workflow.md":                      "# Workflow 设计\n",
		"systems/devops/docs/night-audit-design.md": "# night-audit 专档\n对象级 designRef 命中。\n",
	})
	set, err := docrepo.NewSet("core_design=" + dr)
	if err != nil {
		t.Fatal(err)
	}
	objs := &fakeObjects{objs: []*repository.Object{
		{Kind: "Workflow", Scope: "global", Name: "night-audit",
			Content: []byte("apiVersion: core/v1\nkind: Workflow\nmetadata: {name: night-audit, scope: global}\nspec:\n  designRef: core_design/systems/devops/docs/night-audit-design.md\n")},
		{Kind: "Workflow", Scope: "global", Name: "other"},
	}}
	k, err := sch.Lookup("Workflow")
	if err != nil {
		t.Fatal(err)
	}
	files, err := set.List()
	if err != nil {
		t.Fatal(err)
	}
	m := designFacetPayload(context.Background(), k, "night-audit", files, set, objs)
	obj, _ := m["object"].(map[string]any)
	if obj == nil || obj["designRef"] != "core_design/systems/devops/docs/night-audit-design.md" {
		t.Fatalf("object.designRef 词形未透出: %v", m["object"])
	}
	dd, _ := obj["designDoc"].(map[string]any)
	if dd == nil || !strings.Contains(str(dd["content"]), "对象级 designRef 命中") {
		t.Fatalf("对象级设计文档正文未直显: %v", dd)
	}
	rt, _ := m["runtime"].(map[string]any)
	if c, _ := rt["count"].(int); c != 2 {
		t.Fatalf("运行时清点 count=%v 期望 2", rt["count"])
	}
}

// ④ kind 未注册=404。
func TestDesignFacetUnknownKind404(t *testing.T) {
	ts := designFacetsServer(t)
	if code, _ := facetGet(t, ts, "/v1/scheme/design-facets/NoSuchKind"); code != http.StatusNotFound {
		t.Fatalf("GET=%d 期望 404", code)
	}
}

// ⑤ 面未装配=503（与 /v1/design-docs 同口径）。
func TestDesignFacetsNoRepo503(t *testing.T) {
	sch, err := scheme.Load([]byte(designFacetsScheme))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(New(sch, nil, nil, nil, nil, nil, nil, nil, nil))
	t.Cleanup(ts.Close)
	for _, p := range []string{"/v1/scheme/design-facets", "/v1/scheme/design-facets/Workflow"} {
		if code, m := facetGet(t, ts, p); code != http.StatusServiceUnavailable {
			t.Fatalf("%s GET=%d 期望 503 body=%v", p, code, m)
		}
	}
}
