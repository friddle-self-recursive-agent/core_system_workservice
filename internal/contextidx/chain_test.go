// chain_test.go —— R-TYPE-4 索引面测试：五指针入 DocIndex（ParseDoc 采集）、definedBy trace
// 投影、Index.DocChain(kind) 定位 bundle + 断裂/缺席判定。
package contextidx

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func chainTestSchemeObj(name, body string) *repository.Object {
	return &repository.Object{Kind: "Scheme", Scope: "builtin", Name: name, Content: []byte(body), ResourceVersion: 3}
}

const chainBundleYAML = `apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  conceptRef: core://concepts/workflow.md
  defineRef: core://scheme/defines/Workflow
  docRef: self://scheme/Workflow/scheme.doc.md
  validateRef: self://scheme/Workflow/validate.yaml
  templateRef: self://scheme/Workflow/missing-template.yaml
  kinds:
    - kind: Workflow
      storage: "systems/<s>/instances/<i>/workflows/<name>.yaml"
    - kind: Scheme
      storage: "core/scheme.yaml"
`

func TestParseDocChainRefs(t *testing.T) {
	d := ParseDoc(chainTestSchemeObj("default", chainBundleYAML))
	if d == nil {
		t.Fatal("ParseDoc=nil")
	}
	if len(d.ChainRefs) != 5 {
		t.Fatalf("ChainRefs=%v want 5 指针", d.ChainRefs)
	}
	if d.ChainRefs[scheme.ChainRoleConcept] != "core://concepts/workflow.md" {
		t.Fatalf("conceptRef=%q", d.ChainRefs[scheme.ChainRoleConcept])
	}
	found := false
	for _, k := range d.BundleKinds {
		if k == "Workflow" {
			found = true
		}
	}
	if !found {
		t.Fatalf("BundleKinds=%v 缺 Workflow", d.BundleKinds)
	}
	// 普通对象零指针零开销。
	plain := ParseDoc(&repository.Object{Kind: "Workflow", Scope: "s", Name: "w", Content: []byte("apiVersion: core/v1\nkind: Workflow\nmetadata: {name: w}\nspec: {}\n")})
	if plain.ChainRefs != nil || plain.BundleKinds != nil {
		t.Fatalf("非 Scheme 对象不应携带链指针: %v / %v", plain.ChainRefs, plain.BundleKinds)
	}
}

func TestIndexDocChainTable(t *testing.T) {
	core, docs := t.TempDir(), t.TempDir()
	mk := func(root, rel string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk(core, "concepts/workflow.md")
	mk(core, "scheme/defines/Workflow")
	mk(docs, "scheme/Workflow/scheme.doc.md")
	mk(docs, "scheme/Workflow/validate.yaml")

	ix := New(nil, nil)
	ix.PutDoc(ParseDoc(chainTestSchemeObj("default", chainBundleYAML)))
	ix.SetChainRoots(core, docs)

	t.Run("全命中+断裂混判", func(t *testing.T) {
		rep, ok := ix.DocChain("Workflow")
		if !ok {
			t.Fatal("bundle 未定位")
		}
		if len(rep.Broken) != 1 || rep.Broken[0].Role != scheme.ChainRoleTemplate {
			t.Fatalf("Broken=%v want 恰 template 断裂（声明了但查无）", rep.Broken)
		}
		for _, l := range rep.Links {
			switch l.Role {
			case scheme.ChainRoleConcept, scheme.ChainRoleDefine, scheme.ChainRoleSchemeDc, scheme.ChainRoleValidate:
				if !l.Present || l.Broken {
					t.Fatalf("role %s 应命中: %+v", l.Role, l)
				}
			}
		}
		if rep.Bundle != "Scheme/builtin/default" {
			t.Fatalf("Bundle=%q", rep.Bundle)
		}
	})
	t.Run("指针缺席的kind=诚实缺席", func(t *testing.T) {
		if _, ok := ix.DocChain("Rule"); ok {
			t.Fatal("无 bundle 声明 Rule——应 ok=false，不造空链")
		}
	})
	t.Run("根缺席=判不了不断裂", func(t *testing.T) {
		ix2 := New(nil, nil)
		ix2.PutDoc(ParseDoc(chainTestSchemeObj("default", chainBundleYAML)))
		rep, ok := ix2.DocChain("Workflow")
		if !ok {
			t.Fatal("bundle 未定位")
		}
		if len(rep.Broken) != 0 || rep.Declared != true {
			t.Fatalf("根缺席应零断裂（判不了）: broken=%d declared=%v", len(rep.Broken), rep.Declared)
		}
	})
}

func TestTraceDefinedBy(t *testing.T) {
	core, docs := t.TempDir(), t.TempDir()
	ix := New(nil, nil)
	ix.PutDoc(ParseDoc(chainTestSchemeObj("default", chainBundleYAML)))
	ix.SetChainRoots(core, docs)
	rep, ok := ix.Trace("Scheme", "builtin", "default")
	if !ok {
		t.Fatal("trace 未命中")
	}
	if len(rep.DefinedBy) != 5 {
		t.Fatalf("DefinedBy=%d want 5（五指针固定序同构投影）", len(rep.DefinedBy))
	}
	if rep.DefinedBy[0].Doc != "core://concepts/workflow.md" || rep.DefinedBy[0].Resolved {
		t.Fatalf("首条=%+v（core:// 文件不在索引=悬空如实标注）", rep.DefinedBy[0])
	}
	// stale 派生面：definedBy 指针纳入 deriveStale（指针无 designRev 槽=不误判 stale）。
	if st, _ := ix.deriveStale(ParseDoc(chainTestSchemeObj("default", chainBundleYAML))); st {
		t.Fatal("指针无对齐 rv 不得判 stale")
	}
}
