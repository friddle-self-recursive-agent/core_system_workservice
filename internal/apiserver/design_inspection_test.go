// design_inspection_test.go —— #280 功能巡检核对面机械回归：
// ① 三分类×scope 核对确定性（链接失效/对象键失效/VerifyReport 搬运/巡检节建议）；
// ② 证据纪律（读面缺席=不判失效；零发现=诚实「未见异常」不冒充有货）；
// ③ 落稿词形（sectionMarkdown 异常→优化→失效 + [scope] 标注 + 建议）；
// ④ 路由接线（503 未装配 / 404 文档缺席）。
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
)

// fakeDocs 巡检测试假面（DesignDocs 窄口）。
type fakeDocs struct {
	files []docrepo.File
	docs  map[string]*docrepo.Doc
}

func (f *fakeDocs) List() ([]docrepo.File, error) { return f.files, nil }
func (f *fakeDocs) Read(repo, path string) (*docrepo.Doc, error) {
	d, ok := f.docs[repo+"/"+path]
	if !ok {
		return nil, docrepo.ErrNotFound
	}
	return d, nil
}
func (f *fakeDocs) ReadSidecar(repo, path string) (*docrepo.Doc, error) { return nil, docrepo.ErrNotFound }
func (f *fakeDocs) Apply(_ context.Context, _ docrepo.ApplyRequest) (*docrepo.Result, error) {
	return nil, docrepo.ErrNoEngine
}
func (f *fakeDocs) WriteEnabled() bool { return false }

// inspObjects 巡检测试假面（ObjectSource 窄口——复用既有 fakeObjects 的 kind 过滤口径，
// 另立按名建源以免与 scheme_design_test 的 fixture 互踩）。
type inspObjects struct {
	objs map[string][]*repository.Object // kind → objects
}

func (f *inspObjects) Get(_ context.Context, kind, _, _ string) (*repository.Object, error) {
	for _, o := range f.objs[kind] {
		return o, nil
	}
	return nil, repository.ErrNotFound
}
func (f *inspObjects) List(_ context.Context, kind, _ string) ([]*repository.Object, error) {
	return f.objs[kind], nil
}

func inspFixtureDocs() *fakeDocs {
	return &fakeDocs{
		files: []docrepo.File{
			{Repo: "core_design", Path: "workflows/run.md", Sha: "a1"},
			{Repo: "core_design", Path: "concepts/overview.md", Sha: "a2"},
		},
		docs: map[string]*docrepo.Doc{
			"core_design/workflows/run.md": {
				Repo: "core_design", Path: "workflows/run.md", Sha: "a1",
				ContentStr: "# run\n\n见 [概览](../concepts/overview.md) 与 [缺失](./gone.md)。\n\n流程键：Workflow/global/run-flow 与 ConnectorOps/ingest/main。\n",
			},
			"core_design/workflows/clean.md": {
				Repo: "core_design", Path: "workflows/clean.md", Sha: "a3",
				ContentStr: "# clean\n\n零外部引用。\n\n## 功能巡检\n\n上一轮已落稿。\n",
			},
		},
	}
}

func TestDesignInspectionCategoriesAndScopes(t *testing.T) {
	objs := &inspObjects{objs: map[string][]*repository.Object{
		"Workflow": {{Kind: "Workflow", Scope: "global", Name: "run-flow", Content: []byte("metadata:\n  name: run-flow\n")}},
		"VerifyReport": {{Kind: "VerifyReport", Scope: "global", Name: "builtin-verify-report", Content: []byte(
			"metadata:\n  name: builtin-verify-report\n  scope: global\nspec:\n  summary:\n    pages: 5\n    ok: 3\n    fail: 1\n    missing: 1\n    p2: 2\n")}},
	}}
	payload, err := designInspectionPayload(context.Background(), inspFixtureDocs(), objs, "core_design", "workflows/run.md")
	if err != nil {
		t.Fatalf("巡检核对应零错误: %v", err)
	}
	raw, _ := json.Marshal(payload)
	var p struct {
		Findings []inspFinding `json:"findings"`
		Summary  struct {
			Counts map[string]int `json:"counts"`
			Scopes map[string]int `json:"scopes"`
		} `json:"summary"`
		Section string `json:"sectionMarkdown"`
		SHA     string `json:"sha"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("投影不可解析: %v", err)
	}
	if p.SHA != "a1" {
		t.Fatalf("sha 应随文档回带，实得 %q", p.SHA)
	}
	var gotInvalidDocs, gotInvalidEngine, gotAbnormalUI, gotSuggestUI bool
	for _, f := range p.Findings {
		switch {
		case f.Category == "失效" && f.Scope == "docs" && strings.Contains(f.Evidence, "gone.md"):
			gotInvalidDocs = true
		case f.Category == "失效" && f.Scope == "engine" && strings.Contains(f.Evidence, "run-flow"):
			t.Fatalf("在册 Workflow/global/run-flow 不应判失效: %+v", f)
		case f.Category == "失效" && f.Scope == "connector" && strings.Contains(f.Evidence, "ConnectorOps/ingest/main"):
			gotInvalidEngine = true
		case f.Category == "异常" && f.Scope == "ui" && strings.Contains(f.Evidence, "fail=1"):
			gotAbnormalUI = true
		case f.Category == "优化" && f.Scope == "ui" && strings.Contains(f.Evidence, "P2=2"):
			gotSuggestUI = true
		}
	}
	if !gotInvalidDocs || !gotInvalidEngine || !gotAbnormalUI || !gotSuggestUI {
		t.Fatalf("三分类×scope 命中不全: %+v", p.Findings)
	}
	if p.Summary.Counts["异常"] < 2 { // fail=1 + missing=1 两条款
		t.Fatalf("异常计数应对齐 VerifyReport 搬运，实得 %+v", p.Summary.Counts)
	}
	// 落稿词形：异常节在前、[scope] 标注、建议句在场。
	if !strings.Contains(p.Section, "## 功能巡检") || !strings.Contains(p.Section, "### 异常") ||
		!strings.Contains(p.Section, "### 优化") || !strings.Contains(p.Section, "### 失效") ||
		!strings.Contains(p.Section, "[ui]") || !strings.Contains(p.Section, "[connector]") {
		t.Fatalf("落稿词形不符（三分类+scope 标注）: %s", p.Section)
	}
	if strings.Index(p.Section, "### 异常") > strings.Index(p.Section, "### 失效") {
		t.Fatalf("分类序应异常→优化→失效: %s", p.Section)
	}
}

func TestDesignInspectionEvidenceDiscipline(t *testing.T) {
	// 读面缺席（objects=nil / 清单空）：不判失效、不编造 VerifyReport 结论。
	// 零发现文档：无外部引用 + 已含功能巡检节 + 对象读面缺席（objects=nil）。
	payload, err := designInspectionPayload(context.Background(), inspFixtureDocs(), nil, "core_design", "workflows/clean.md")
	if err != nil {
		t.Fatalf("读面缺席应零错误: %v", err)
	}
	raw, _ := json.Marshal(payload)
	var p struct {
		Findings []inspFinding `json:"findings"`
		Section  string        `json:"sectionMarkdown"`
	}
	_ = json.Unmarshal(raw, &p)
	for _, f := range p.Findings {
		if f.Scope == "engine" && f.Category == "失效" {
			t.Fatalf("对象读面缺席不得判失效（纪律 2）: %+v", f)
		}
		if f.Scope == "ui" {
			t.Fatalf("VerifyReport 读面缺席不得搬运结论: %+v", f)
		}
	}
	if !strings.Contains(p.Section, "未见异常") {
		t.Fatalf("零命中应诚实「未见异常」: %s", p.Section)
	}
}

func TestDesignInspectionRoutes(t *testing.T) {
	docs := inspFixtureDocs()
	mux := http.NewServeMux()
	registerDesignInspectionRoutes(mux, docs, nil)

	if res := httptest.NewRecorder(); true {
		mux.ServeHTTP(res, httptest.NewRequest("GET", "/v1/design-docs/inspection/core_design/workflows/run.md", nil))
		if res.Code != http.StatusOK {
			t.Fatalf("在册文档应 200，实得 %d", res.Code)
		}
	}
	res := httptest.NewRecorder()
	mux.ServeHTTP(res, httptest.NewRequest("GET", "/v1/design-docs/inspection/core_design/gone.md", nil))
	if res.Code != http.StatusNotFound {
		t.Fatalf("缺席文档应 404，实得 %d", res.Code)
	}
	res2 := httptest.NewRecorder()
	_ = res2
	mux3 := http.NewServeMux()
	registerDesignInspectionRoutes(mux3, nil, nil)
	res3 := httptest.NewRecorder()
	mux3.ServeHTTP(res3, httptest.NewRequest("GET", "/v1/design-docs/inspection/a/b.md", nil))
	if res3.Code != http.StatusServiceUnavailable {
		t.Fatalf("面未装配应 503，实得 %d", res3.Code)
	}
}
