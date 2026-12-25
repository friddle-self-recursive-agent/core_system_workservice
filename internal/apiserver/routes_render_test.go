// routes_render_test.go —— issue #394 渲染面路由测试：adapters 矩阵 / 渲染出口 / assets 受控服务。
package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

const renderFixtureScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
    - {kind: VerifyReport, builtin: true, storage: "global/verify-reports/<name>.yaml"}
    - {kind: DocumentDiff, builtin: true, storage: "global/document-diffs/<name>.yaml"}
`

// fakeRenderSource ObjectSource 假账（maps 形态）。
type fakeRenderSource struct {
	objs map[string]*repository.Object
	list map[string][]*repository.Object
}

func (f *fakeRenderSource) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	if o, ok := f.objs[kind+"/"+scope+"/"+name]; ok {
		return o, nil
	}
	return nil, repository.ErrNotFound
}

func (f *fakeRenderSource) List(_ context.Context, kind, _ string) ([]*repository.Object, error) {
	return f.list[kind], nil
}

func renderFixtures() *fakeRenderSource {
	return &fakeRenderSource{
		objs: map[string]*repository.Object{
			"VerifyReport/global/r2": {Kind: "VerifyReport", Scope: "global", Name: "r2", Content: []byte(
				"apiVersion: core/v1\nkind: VerifyReport\nmetadata: {name: r2, scope: global}\nspec:\n  run: 2\n  target: \"Workflow/global/daily\"\n" +
					"  summary: {pages: 1, ok: 1}\n  pages:\n    - {route: /login, verdict: pass, screenshot: \"/data/shots/02-login.png\", findings: []}\n")},
			"DocumentDiff/global/d1": {Kind: "DocumentDiff", Scope: "global", Name: "d1", Content: []byte(
				"apiVersion: core/v1\nkind: DocumentDiff\nmetadata: {name: d1}\nspec:\n  verdict: 改了 X\n")},
		},
		list: map[string][]*repository.Object{
			"VerifyReport": {
				{Kind: "VerifyReport", Scope: "global", Name: "r1", Content: []byte(
					"apiVersion: core/v1\nkind: VerifyReport\nmetadata: {name: r1}\nspec:\n  run: 1\n  target: \"Workflow/global/daily\"\n" +
						"  summary: {pages: 1, p0: 4}\n  pages:\n    - {route: /login, verdict: fail, findings: [{severity: P0, message: 页面挂了}]}\n")},
			},
		},
	}
}

func renderServer(t *testing.T, src ObjectSource, opts ...Option) *httptest.Server {
	t.Helper()
	sch, err := scheme.Load([]byte(renderFixtureScheme))
	if err != nil {
		t.Fatalf("scheme.Load: %v", err)
	}
	return httptest.NewServer(New(sch, src, nil, nil, nil, nil, nil, nil, nil, opts...))
}

func TestRenderAdaptersMatrix(t *testing.T) {
	ts := renderServer(t, renderFixtures())
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/v1/render/adapters")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("code=%d want 200", resp.StatusCode)
	}
	body := readAllBody(t, resp)
	for _, want := range []string{"pageaudit-report", "yaml-tree", "document-diff-reader", "VerifyReport"} {
		if !strings.Contains(body, want) {
			t.Fatalf("矩阵缺 %q，得: %s", want, body)
		}
	}
}

func TestRenderObjectMarkdownAndDiff(t *testing.T) {
	ts := renderServer(t, renderFixtures())
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/v1/render/VerifyReport/global/r2?format=markdown")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	body := readAllBody(t, resp)
	if resp.StatusCode != 200 || !strings.Contains(body, "pageaudit-report") || !strings.Contains(body, "Page Audit") {
		t.Fatalf("markdown 渲染 code=%d body=%s", resp.StatusCode, body)
	}
	// diff=prev：同 target 上一版 r1。
	resp2, err := http.Get(ts.URL + "/v1/render/VerifyReport/global/r2?format=markdown&diff=prev")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	b2 := readAllBody(t, resp2)
	if resp2.StatusCode != 200 || !strings.Contains(b2, "diffFrom") {
		t.Fatalf("diff=prev body=%s", b2)
	}
	// html 形态 + 默认 DocumentDiff markdown。
	resp3, err := http.Get(ts.URL + "/v1/render/VerifyReport/global/r2?format=html")
	if err != nil {
		t.Fatal(err)
	}
	defer resp3.Body.Close()
	if !strings.Contains(readAllBody(t, resp3), "text/html") {
		t.Fatalf("html mime 缺席")
	}
}

func TestRenderHonestAbsence(t *testing.T) {
	ts := renderServer(t, renderFixtures())
	defer ts.Close()
	// 未注册 kind = 400 形态闸。
	resp, err := http.Get(ts.URL + "/v1/render/NopeKind/global/x?format=markdown")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("未注册 kind code=%d want 400", resp.StatusCode)
	}
	// 对象缺席 = 404。
	resp2, err := http.Get(ts.URL + "/v1/render/VerifyReport/global/ghost?format=markdown")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotFound {
		t.Fatalf("对象缺席 code=%d want 404", resp2.StatusCode)
	}
	// 格式缺席 = 404（DocumentDiff 无 html 形态）。
	resp3, err := http.Get(ts.URL + "/v1/render/DocumentDiff/global/d1?format=html")
	if err != nil {
		t.Fatal(err)
	}
	defer resp3.Body.Close()
	if resp3.StatusCode != http.StatusNotFound {
		t.Fatalf("格式缺席 code=%d want 404", resp3.StatusCode)
	}
	// 非 GET = 405（mux 方法闸）。
	resp4, err := http.Post(ts.URL+"/v1/render/VerifyReport/global/r2", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp4.Body.Close()
	if resp4.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST code=%d want 405", resp4.StatusCode)
	}
}

func TestAssetsRouteGateAndServe(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "r1"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "r1", "01-login.png"), []byte("PNGDATA"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// 越出白名单根的文件：不在根内即 404/拒绝。
	ts := renderServer(t, renderFixtures(), WithAssetRoots([]string{root}))
	defer ts.Close()
	// 合法取图。
	resp, err := http.Get(ts.URL + "/v1/assets/r1/01-login.png")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || readAllBody(t, resp) != "PNGDATA" {
		t.Fatalf("合法 asset code=%d", resp.StatusCode)
	}
	// 路径穿越（编码形态绕 mux 清洗）= 拒绝。
	resp2, err := http.Get(ts.URL + "/v1/assets/..%2F..%2Fetc%2Fpasswd")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotFound {
		t.Fatalf("穿越 code=%d want 404", resp2.StatusCode)
	}
	// file:// 绝对路径逃逸=拒绝。
	resp3, err := http.Get(ts.URL + "/v1/assets/file://%2Fetc%2Fpasswd")
	if err != nil {
		t.Fatal(err)
	}
	defer resp3.Body.Close()
	if resp3.StatusCode != http.StatusNotFound {
		t.Fatalf("绝对逃逸 code=%d want 404", resp3.StatusCode)
	}
	// 根外白名单缺席文件=404。
	resp4, err := http.Get(ts.URL + "/v1/assets/r1/ghost.png")
	if err != nil {
		t.Fatal(err)
	}
	defer resp4.Body.Close()
	if resp4.StatusCode != http.StatusNotFound {
		t.Fatalf("缺席 asset code=%d want 404", resp4.StatusCode)
	}
}

func readAllBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 1024)
	for {
		n, err := resp.Body.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if err != nil {
			break
		}
	}
	return string(buf)
}
