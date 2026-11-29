package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

/* #73 后端映射表单测：显式映射从 scheme docTypes + 设计仓文档索引派生，
 * 不靠 repoOfScope 词形猜仓；缺映射/歧义=不占键（前端诚实空态）。 */

// docMapFixtureScheme 最小 scheme 声明：设计文档 docType（Goal→ServiceDesc、ImplDoc→
// ServiceInstance）+ 运行期 docType（BugDoc，category=runtime）。
func docMapFixtureScheme() *scheme.Scheme {
	return &scheme.Scheme{Spec: scheme.SpecBody{DocTypes: []scheme.DocType{
		{Name: "Goal", Category: "design", AppliesTo: "ServiceDesc"},
		{Name: "Desc", Category: "design", AppliesTo: "ServiceDesc"},
		{Name: "ImplDoc", Category: "design", AppliesTo: "ServiceInstance"},
		{Name: "BugDoc", Category: "runtime", AppliesTo: "ServiceInstance"},
	}}}
}

// docMapFixtureFiles 实测文档索引：deploy/developer/self-recursive 在 instance/impl/；
// goal.md 是 docType 同名通用文件；user-system 双仓（impl/ 与 concepts/）需 impl 优先。
func docMapFixtureFiles() []docrepo.File {
	return []docrepo.File{
		{Repo: "core_design", Path: "goal.md", Sha: "a"},
		{Repo: "core_design", Path: "concepts/user-system.md", Sha: "b"},
		{Repo: "core_design", Path: "systems/builtin/deploy-system/goal.md", Sha: "c"},
		{Repo: "core_system_instance", Path: "impl/deploy-system.md", Sha: "d"},
		{Repo: "core_system_instance", Path: "impl/developer-system.md", Sha: "e"},
		{Repo: "core_system_instance", Path: "impl/self-recursive-core.md", Sha: "f"},
		{Repo: "core_system_instance", Path: "impl/user-system.md", Sha: "g"},
		{Repo: "core_system_instance", Path: "acceptance/bugs/bug.md", Sha: "h"},
		{Repo: "core_system_instance", Path: "impl/deploy-system.md.metadatainfo", Sha: "i"},
	}
}

func TestBuildDocMapServiceDescRealSamples(t *testing.T) {
	objs := []DocMapObject{
		{Kind: "ServiceDesc", Scope: "deploy-system", Name: "deploy-system"},
		{Kind: "ServiceDesc", Scope: "developer-system", Name: "developer-system"},
		{Kind: "ServiceDesc", Scope: "self-recursive-core", Name: "self-recursive-core"},
		{Kind: "ServiceDesc", Scope: "user-system", Name: "user-system"}, // 双仓碰撞→impl 优先
		{Kind: "ServiceDesc", Scope: "deploy-system", Name: "goal"},      // docType 同名→未登记
		{Kind: "ServiceDesc", Scope: "unknown", Name: "no-such-doc"},     // 无文档→未登记
		{Kind: "BugDoc", Scope: "x", Name: "deploy-system"},              // 运行期 kind→未登记
	}
	m := BuildDocMap(objs, docMapFixtureFiles(), docMapFixtureScheme())

	want := map[string]DocMapEntry{
		docMapKey("ServiceDesc", "deploy-system", "deploy-system"): {
			Kind: "ServiceDesc", Scope: "deploy-system", Name: "deploy-system",
			Repo: "core_system_instance", Path: "impl/deploy-system.md",
		},
		docMapKey("ServiceDesc", "developer-system", "developer-system"): {
			Kind: "ServiceDesc", Scope: "developer-system", Name: "developer-system",
			Repo: "core_system_instance", Path: "impl/developer-system.md",
		},
		docMapKey("ServiceDesc", "self-recursive-core", "self-recursive-core"): {
			Kind: "ServiceDesc", Scope: "self-recursive-core", Name: "self-recursive-core",
			Repo: "core_system_instance", Path: "impl/self-recursive-core.md",
		},
		docMapKey("ServiceDesc", "user-system", "user-system"): {
			Kind: "ServiceDesc", Scope: "user-system", Name: "user-system",
			Repo: "core_system_instance", Path: "impl/user-system.md", // 不是 core_design/concepts/
		},
	}
	if len(m) != len(want) {
		t.Fatalf("映射条数=%d，期望 %d；实得键=%v", len(m), len(want), keysOf(m))
	}
	for k, w := range want {
		got, ok := m[k]
		if !ok {
			t.Errorf("缺映射键 %q", k)
			continue
		}
		if got != w {
			t.Errorf("键 %q 映射=%+v，期望 %+v", k, got, w)
		}
	}
	for _, k := range []string{
		docMapKey("ServiceDesc", "deploy-system", "goal"),
		docMapKey("ServiceDesc", "unknown", "no-such-doc"),
		docMapKey("BugDoc", "x", "deploy-system"),
	} {
		if _, ok := m[k]; ok {
			t.Errorf("未登记对象 %q 不应占键（诚实空态）", k)
		}
	}
}

func keysOf(m map[string]DocMapEntry) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sortStrings(out)
	return out
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func TestBuildDocMapAmbiguousStaysUnregistered(t *testing.T) {
	// 同名同排名（都非 impl/、路径等长）→歧义不猜，宁可空态。
	files := []docrepo.File{
		{Repo: "repo_a", Path: "docs/svc.md", Sha: "1"},
		{Repo: "repo_b", Path: "docs/svc.md", Sha: "2"},
	}
	m := BuildDocMap([]DocMapObject{{Kind: "ServiceDesc", Scope: "svc", Name: "svc"}}, files, docMapFixtureScheme())
	if len(m) != 0 {
		t.Fatalf("歧义落点必须不登记，实得 %+v", m)
	}
}

// fakeDocMapDocs 只实现 List（其余方法由内嵌 nil 接口提升，测试不触达）。
type fakeDocMapDocs struct {
	DesignDocs
	files []docrepo.File
	err   error
}

func (f *fakeDocMapDocs) List() ([]docrepo.File, error) { return f.files, f.err }

type fakeDocMapObjects struct {
	rows map[string][]*repository.Object
}

func (f *fakeDocMapObjects) Get(context.Context, string, string, string) (*repository.Object, error) {
	return nil, nil
}
func (f *fakeDocMapObjects) List(_ context.Context, kind, _ string) ([]*repository.Object, error) {
	return f.rows[kind], nil
}

func TestDocMapRoutePayload(t *testing.T) {
	objs := &fakeDocMapObjects{rows: map[string][]*repository.Object{
		"ServiceDesc": {
			{Kind: "ServiceDesc", Scope: "deploy-system", Name: "deploy-system"},
		},
	}}
	docs := &fakeDocMapDocs{files: docMapFixtureFiles()}
	payload, err := docMapPayload(objs, docs, docMapFixtureScheme())
	if err != nil {
		t.Fatalf("docMapPayload 失败: %v", err)
	}
	if payload["count"] != 1 {
		t.Fatalf("count=%v，期望 1", payload["count"])
	}
	byKey, ok := payload["byKey"].(map[string]DocMapEntry)
	if !ok {
		t.Fatalf("byKey 类型=%T", payload["byKey"])
	}
	got := byKey[docMapKey("ServiceDesc", "deploy-system", "deploy-system")]
	if got.Repo != "core_system_instance" || got.Path != "impl/deploy-system.md" {
		t.Fatalf("落点=%+v，期望 core_system_instance/impl/deploy-system.md", got)
	}

	// 路由层：GET /v1/docmap 200 + 同一 byKey；设计文档面缺席=503（不冒充空表）。
	mux := http.NewServeMux()
	registerDocMapRoutes(&deps{sch: docMapFixtureScheme(), objects: objs, o: &options{designDocs: docs}}, mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/docmap", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/docmap status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Count int                      `json:"count"`
		ByKey map[string]DocMapEntry   `json:"byKey"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("JSON 解析失败: %v", err)
	}
	if body.Count != 1 || body.ByKey[docMapKey("ServiceDesc", "deploy-system", "deploy-system")].Path != "impl/deploy-system.md" {
		t.Fatalf("路由载荷不符: count=%d byKey=%+v", body.Count, body.ByKey)
	}

	mux2 := http.NewServeMux()
	registerDocMapRoutes(&deps{sch: docMapFixtureScheme(), objects: objs, o: &options{}}, mux2)
	rec2 := httptest.NewRecorder()
	mux2.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/v1/docmap", nil))
	if rec2.Code != http.StatusServiceUnavailable {
		t.Fatalf("面缺席应 503，实得 %d body=%s", rec2.Code, rec2.Body.String())
	}
}
