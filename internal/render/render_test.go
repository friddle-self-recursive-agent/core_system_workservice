// render_test.go —— issue #394 渲染骨架测试：registry 分发 / 内置三 renderer / asset 穿越闸。
package render

import (
	"context"
	"strings"
	"testing"
)

type fakeGetter struct {
	objs  map[string]*Object            // kind/scope/name → obj
	lists map[string][]*Object          // kind → rows
	miss  error
}

func (f *fakeGetter) GetRenderObject(_ context.Context, kind, scope, name string) (*Object, error) {
	if o, ok := f.objs[kind+"/"+scope+"/"+name]; ok {
		return o, nil
	}
	if f.miss != nil {
		return nil, f.miss
	}
	return nil, ErrNotFound
}

func (f *fakeGetter) ListRenderObjects(_ context.Context, kind, _ string) ([]*Object, error) {
	return f.lists[kind], nil
}

// ErrNotFound 缺席词形（route 层 404 诚实词形；render 层直透错误）。
type notFoundErr struct{}

func (notFoundErr) Error() string { return "object not found" }

var ErrNotFound error = notFoundErr{}

func verifyYAML(name, target string, run int64, verdict, shot string, findings int) string {
	var fs strings.Builder
	for i := 0; i < findings; i++ {
		fs.WriteString("      - {severity: P0, message: 问题")
		fs.WriteString(string(rune('0' + i)))
		fs.WriteString("}\n")
	}
	return "apiVersion: core/v1\nkind: VerifyReport\nmetadata: {name: " + name + ", scope: global}\n" +
		"spec:\n  run: " + string(rune('0'+run)) + "\n  target: \"" + target + "\"\n" +
		"  summary: {pages: 1, ok: 1, fail: 0, p0: " + string(rune('0'+findings)) + "}\n" +
		"  pages:\n" +
		"    - route: /login\n" +
		"      verdict: " + verdict + "\n" +
		"      screenshot: \"" + shot + "\"\n" +
		"      findings:\n" + fs.String()
}

func newRegistry(t *testing.T, g Getter) *Registry {
	t.Helper()
	reg := NewRegistry()
	if err := RegisterBuiltin(reg, g); err != nil {
		t.Fatalf("RegisterBuiltin: %v", err)
	}
	return reg
}

func TestRegistryResolve(t *testing.T) {
	g := &fakeGetter{objs: map[string]*Object{}}
	reg := newRegistry(t, g)

	// 显式 kind 命中 pageaudit-report（非通配兜底）。
	id, _, ok := reg.Resolve("VerifyReport", nil, "markdown")
	if !ok || id != "pageaudit-report" {
		t.Fatalf("VerifyReport/markdown resolve=%q ok=%v want pageaudit-report", id, ok)
	}
	// 兜底词形：任意注册 kind 走 yaml-tree。
	id, _, ok = reg.Resolve("Workflow", nil, "structured-tree")
	if !ok || id != "yaml-tree" {
		t.Fatalf("Workflow/structured-tree resolve=%q ok=%v want yaml-tree", id, ok)
	}
	// VerifyReport 也能走兜底 structured-tree。
	id, _, ok = reg.Resolve("VerifyReport", nil, "structured-tree")
	if !ok || id != "yaml-tree" {
		t.Fatalf("VerifyReport/structured-tree resolve=%q want yaml-tree", id)
	}
	// 格式缺席=不命中（诚实缺席词形）。
	if _, _, ok := reg.Resolve("Workflow", nil, "markdown"); ok {
		t.Fatalf("Workflow/markdown 不应有适配器")
	}
	// 重复注册=错误（内置名是契约）。
	if err := reg.Register("yaml-tree", &yamlTreeRenderer{}); err == nil {
		t.Fatalf("重复注册应报错")
	}
}

func TestPageAuditReportDiff(t *testing.T) {
	g := &fakeGetter{
		objs: map[string]*Object{
			"VerifyReport/global/r2": {Kind: "VerifyReport", Scope: "global", Name: "r2",
				Content: []byte(verifyYAML("r2", "Workflow/global/daily", 2, "pass", "/data/shots/02-login.png", 0))},
		},
		lists: map[string][]*Object{
			"VerifyReport": {
				{Kind: "VerifyReport", Scope: "global", Name: "r1",
					Content: []byte(verifyYAML("r1", "Workflow/global/daily", 1, "fail", "/data/shots/01-login.png", 2))},
				{Kind: "VerifyReport", Scope: "global", Name: "other",
					Content: []byte(verifyYAML("other", "Workflow/global/other", 1, "fail", "", 1))},
			},
		},
	}
	reg := newRegistry(t, g)
	_, ren, ok := reg.Resolve("VerifyReport", nil, "markdown")
	if !ok {
		t.Fatalf("resolve markdown 失败")
	}
	res, err := ren.Render(context.Background(), Ref{Kind: "VerifyReport", Scope: "global", Name: "r2"}, "markdown", DiffOpts{Diff: "prev"})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	body := string(res.Body)
	if !strings.Contains(body, "#2") || !strings.Contains(body, "P0 2→0") {
		t.Fatalf("markdown 应含 run 与 P0 趋势，得: %s", body)
	}
	if len(res.Assets) != 1 || res.Assets[0].URI != "file:///data/shots/02-login.png" {
		t.Fatalf("assets 词形应含 file:// 截图，得 %+v", res.Assets)
	}
	if res.DiffFrom == nil {
		t.Fatalf("diff=prev 应给 DiffFrom")
	}
	if changed, _ := res.DiffFrom["changed"].(int); changed != 1 {
		t.Fatalf("changed=%v want 1（verdict fail→pass）", res.DiffFrom["changed"])
	}
	// html 词形。
	res, err = ren.Render(context.Background(), Ref{Kind: "VerifyReport", Scope: "global", Name: "r2"}, "html", DiffOpts{})
	if err != nil || !strings.Contains(string(res.Body), "<html") {
		t.Fatalf("html 渲染失败: %v", err)
	}
	// 未声明格式=错误。
	if _, err := ren.Render(context.Background(), Ref{}, "png-gallery", DiffOpts{}); err == nil {
		t.Fatalf("png-gallery 应不支持")
	}
}

func TestDocumentDiffReader(t *testing.T) {
	g := &fakeGetter{objs: map[string]*Object{
		"DocumentDiff/global/d1": {Kind: "DocumentDiff", Scope: "global", Name: "d1", Content: []byte(
			"apiVersion: core/v1\nkind: DocumentDiff\nmetadata: {name: d1}\nspec:\n  run: 7\n  verdict: |\n    改了 X\n    通过\n  changes:\n    - fix A\n    - fix B\n")},
	}}
	reg := newRegistry(t, g)
	_, ren, ok := reg.Resolve("DocumentDiff", nil, "markdown")
	if !ok {
		t.Fatalf("DocumentDiff/markdown 应命中 document-diff-reader")
	}
	res, err := ren.Render(context.Background(), Ref{Kind: "DocumentDiff", Scope: "global", Name: "d1"}, "markdown", DiffOpts{})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	body := string(res.Body)
	for _, want := range []string{"改动判决", "fix A", "fix B", "通过"} {
		if !strings.Contains(body, want) {
			t.Fatalf("markdown 缺 %q，得: %s", want, body)
		}
	}
}

func TestYamlTree(t *testing.T) {
	g := &fakeGetter{objs: map[string]*Object{
		"Workflow/global/w": {Kind: "Workflow", Scope: "global", Name: "w", Content: []byte("apiVersion: core/v1\nkind: Workflow\nmetadata: {name: w}\nspec: {entry: x}\n")},
	}}
	reg := newRegistry(t, g)
	_, ren, _ := reg.Resolve("Workflow", nil, "structured-tree")
	res, err := ren.Render(context.Background(), Ref{Kind: "Workflow", Scope: "global", Name: "w"}, "structured-tree", DiffOpts{})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !strings.Contains(string(res.Body), `"kind": "Workflow"`) && !strings.Contains(string(res.Body), `"kind":"Workflow"`) {
		t.Fatalf("structured-tree 应为 JSON 词形，得: %s", string(res.Body))
	}
}

func TestAssetPathGate(t *testing.T) {
	// 穿越拒绝（硬红线）。
	for _, bad := range []string{"../etc/passwd", "a/../../b", "/etc/passwd", "", "..%2fetc"} {
		if _, err := ResolveAssetPath([]string{"/data/shots"}, bad); err == nil {
			t.Fatalf("asset %q 应被拒绝", bad)
		}
	}
	// 根内合法路径。
	abs, err := ResolveAssetPath([]string{"/data/shots"}, "r1/01-login.png")
	if err != nil || abs != "/data/shots/r1/01-login.png" {
		t.Fatalf("abs=%q err=%v", abs, err)
	}
	// file:// 词形剥离。
	abs, err = ResolveAssetPath([]string{"/data/shots"}, "file:///data/shots/r1/01.png")
	if err != nil || abs != "/data/shots/r1/01.png" {
		t.Fatalf("file:// abs=%q err=%v", abs, err)
	}
	// 缺席根=出厂默认根。
	roots, err := AssetRoots(nil)
	if err != nil || len(roots) != 1 || roots[0] != DefaultAssetRoot {
		t.Fatalf("缺省根=%v err=%v", roots, err)
	}
	// 相对根=拒绝。
	if _, err := AssetRoots([]string{"relative/path"}); err == nil {
		t.Fatalf("相对根应拒绝")
	}
}

func TestLabelsOf(t *testing.T) {
	labels := LabelsOf([]byte("metadata: {name: x, labels: {core/origin: page-audit}}\n"))
	if labels["core/origin"] != "page-audit" {
		t.Fatalf("labels=%v", labels)
	}
	if LabelsOf([]byte("metadata: {name: x}\n")) != nil {
		t.Fatalf("无 labels 应 nil")
	}
}
