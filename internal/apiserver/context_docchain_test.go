// context_docchain_test.go —— GET /v1/docchain/{kind} 面验收（R-TYPE-4 / P1 警告态）：
// bundle 定位 + 断裂计数 + content 预载（点开必真开）；无 bundle=404 诚实缺席；词形错=400。
package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

const chainTestBundle = `apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  conceptRef: core://concepts/workflow.md
  validateRef: self://scheme/Workflow/validate.yaml
  kinds: [{kind: Workflow, storage: "x/<name>.yaml"}]
`

func chainSrc(t *testing.T) (*ctxFakeSrc, string, string) {
	t.Helper()
	core, docs := t.TempDir(), t.TempDir()
	mk := func(root, rel, body string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk(core, "concepts/workflow.md", "# workflow 概念")
	mk(docs, "scheme/Workflow/validate.yaml", "apiVersion: core/v1\n")
	return &ctxFakeSrc{objs: []*repository.Object{
		{Kind: "Scheme", Scope: "builtin", Name: "default", Content: []byte(chainTestBundle)},
	}}, core, docs
}

func chainServer(t *testing.T) (*httptest.Server, string, string) {
	t.Helper()
	src, core, docs := chainSrc(t)
	ix := contextidx.New(src, func() []string { return []string{"Scheme"} })
	if err := ix.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	ix.SetChainRoots(core, docs)
	ts := httptest.NewServer(New(testScheme(t), nil, nil, nil, nil, nil, nil, nil, nil, WithContextIdx(ix)))
	t.Cleanup(ts.Close)
	return ts, core, docs
}

func TestDocChainRoute(t *testing.T) {
	ts, core, docs := chainServer(t)
	t.Run("命中+断裂+content预载", func(t *testing.T) {
		code, out := ctxGet(t, ts.URL+"/v1/docchain/Workflow")
		if code != http.StatusOK {
			t.Fatalf("code=%d out=%v", code, out)
		}
		if declared, _ := out["declared"].(bool); !declared {
			t.Fatalf("declared 应 true: %v", out)
		}
		if n, _ := out["brokenCount"].(float64); int(n) != 0 {
			t.Fatalf("brokenCount=%v（两指针均命中 fixture）", out["brokenCount"])
		}
		links, _ := out["links"].([]any)
		if len(links) != 5 {
			t.Fatalf("links=%d want 5 固定行", len(links))
		}
		first, _ := links[0].(map[string]any)
		if first["content"] == "" {
			t.Fatalf("在场链应附 content 预载: %v", first)
		}
	})
	t.Run("无bundle声明=404诚实缺席", func(t *testing.T) {
		code, _ := ctxGet(t, ts.URL+"/v1/docchain/Rule")
		if code != http.StatusNotFound {
			t.Fatalf("code=%d want 404", code)
		}
	})
	t.Run("词形错=400", func(t *testing.T) {
		code, _ := ctxGet(t, ts.URL+"/v1/docchain/Rule/extra")
		if code != http.StatusBadRequest {
			t.Fatalf("code=%d want 400", code)
		}
	})
	t.Run("断裂行broken标记", func(t *testing.T) {
		// 覆盖断裂词形：加一个坏 bundle（同 kind 第二声明——按键序取首个，故用独立索引）。
		src, _, _ := chainSrc(t)
		src.objs = []*repository.Object{{Kind: "Scheme", Scope: "builtin", Name: "default",
			Content: []byte(`kind: Scheme
metadata: {name: default}
spec:
  version: core/v1
  docRef: self://scheme/Workflow/ghost.md
  kinds: [{kind: Workflow, storage: "x/<name>.yaml"}]
`)}}
		ix := contextidx.New(src, func() []string { return []string{"Scheme"} })
		if err := ix.Build(context.Background()); err != nil {
			t.Fatal(err)
		}
		ix.SetChainRoots(core, docs)
		ts := httptest.NewServer(New(testScheme(t), nil, nil, nil, nil, nil, nil, nil, nil, WithContextIdx(ix)))
		defer ts.Close()
		code, out := ctxGet(t, ts.URL+"/v1/docchain/Workflow")
		if code != http.StatusOK {
			t.Fatalf("code=%d", code)
		}
		if n, _ := out["brokenCount"].(float64); int(n) != 1 {
			t.Fatalf("brokenCount=%v want 1（docRef 查无对象）", out["brokenCount"])
		}
	})
}
