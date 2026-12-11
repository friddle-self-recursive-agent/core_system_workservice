// docchain_test.go —— R-TYPE-4 docChain 判定原语表驱动测试：全命中（core:// 与 self:// 两词形）、
// 断裂、指针缺席（缺席≠断裂）、词形不识别/根缺席=判不了、路径穿越拒绝。
package scheme

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDocChainTable(t *testing.T) {
	core := t.TempDir()
	docs := t.TempDir()
	// 全命中fixture：core 侧 concept + define；docs 侧 doc/validate/template。
	writeFile := func(root, rel, body string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(core, "concepts/workflow.md", "# workflow")
	writeFile(core, "scheme/defines/Workflow", "define")
	writeFile(docs, "scheme/Workflow/scheme.doc.md", "# doc")
	writeFile(docs, "scheme/Workflow/validate.yaml", "apiVersion: core/v1")
	writeFile(docs, "scheme/Workflow/template.yaml", "spec: {}")
	roots := ChainRoots{CoreRepoRoot: core, DocsRoot: docs}

	tests := []struct {
		name       string
		kind       string
		refs       map[string]string
		roots      ChainRoots
		wantDecl   bool
		wantBroken int
		wantRoles  map[string]string // role→期望词（present|broken|absent|unjudgeable）
	}{
		{
			name: "全命中-两词形混用",
			kind: "Workflow",
			refs: map[string]string{
				ChainRoleConcept:  "core://concepts/workflow.md",
				ChainRoleDefine:   "core://scheme/defines/Workflow",
				ChainRoleSchemeDc: "self://scheme/Workflow/scheme.doc.md",
				ChainRoleValidate: "self://scheme/Workflow/validate.yaml",
				ChainRoleTemplate: "self://scheme/Workflow/template.yaml",
			},
			roots: roots, wantDecl: true, wantBroken: 0,
			wantRoles: map[string]string{ChainRoleConcept: "present", ChainRoleDefine: "present",
				ChainRoleSchemeDc: "present", ChainRoleValidate: "present", ChainRoleTemplate: "present"},
		},
		{
			name: "断裂-声明了但查无对象",
			kind: "Workflow",
			refs: map[string]string{
				ChainRoleConcept: "core://concepts/ghost.md",
			},
			roots: roots, wantDecl: true, wantBroken: 1,
			wantRoles: map[string]string{ChainRoleConcept: "broken"},
		},
		{
			name:  "指针缺席≠断裂",
			kind:  "Workflow",
			refs:  nil,
			roots: roots, wantDecl: false, wantBroken: 0,
			wantRoles: map[string]string{ChainRoleConcept: "absent", ChainRoleTemplate: "absent"},
		},
		{
			name:  "部分缺席-声明的命中缺席的不判",
			kind:  "Rule",
			refs:  map[string]string{ChainRoleSchemeDc: "self://scheme/Workflow/scheme.doc.md"},
			roots: roots, wantDecl: true, wantBroken: 0,
			wantRoles: map[string]string{ChainRoleSchemeDc: "present", ChainRoleConcept: "absent"},
		},
		{
			name:  "词形不识别=判不了不断裂",
			kind:  "Workflow",
			refs:  map[string]string{ChainRoleConcept: "https://example.com/x.md"},
			roots: roots, wantDecl: true, wantBroken: 0,
			wantRoles: map[string]string{ChainRoleConcept: "unjudgeable"},
		},
		{
			name:  "根缺席=判不了不断裂",
			kind:  "Workflow",
			refs:  map[string]string{ChainRoleConcept: "core://concepts/workflow.md"},
			roots: ChainRoots{DocsRoot: docs}, wantDecl: true, wantBroken: 0,
			wantRoles: map[string]string{ChainRoleConcept: "unjudgeable"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rep := DocChain(tc.kind, "core/scheme.yaml", tc.refs, tc.roots, nil)
			if rep.Kind != tc.kind {
				t.Fatalf("Kind=%q want %q", rep.Kind, tc.kind)
			}
			if rep.Declared != tc.wantDecl {
				t.Fatalf("Declared=%v want %v", rep.Declared, tc.wantDecl)
			}
			if len(rep.Broken) != tc.wantBroken {
				t.Fatalf("Broken=%d (%v) want %d", len(rep.Broken), rep.Broken, tc.wantBroken)
			}
			if len(rep.Links) != 5 {
				t.Fatalf("Links=%d want 5（固定五行投影）", len(rep.Links))
			}
			for _, l := range rep.Links {
				want, ok := tc.wantRoles[l.Role]
				if !ok {
					continue
				}
				switch want {
				case "present":
					if !l.Declared || !l.Present || l.Broken {
						t.Fatalf("role %s: got declared=%v present=%v broken=%v, want present", l.Role, l.Declared, l.Present, l.Broken)
					}
				case "broken":
					if !l.Declared || l.Present || !l.Broken {
						t.Fatalf("role %s: got declared=%v present=%v broken=%v, want broken", l.Role, l.Declared, l.Present, l.Broken)
					}
				case "absent":
					if l.Declared || l.Present || l.Broken {
						t.Fatalf("role %s: 缺席指针被判成 declared/present/broken", l.Role)
					}
				case "unjudgeable":
					if !l.Declared || l.Present || l.Broken || l.Note == "" {
						t.Fatalf("role %s: 判不了的指针须 declared+不断裂+带诚实注记（note=%q）", l.Role, l.Note)
					}
				}
			}
		})
	}
}

func TestResolveChainPointerRejectsTraversal(t *testing.T) {
	roots := ChainRoots{CoreRepoRoot: "/core", DocsRoot: "/docs"}
	for _, p := range []string{"core://../escape.md", "core:///abs.md", "self://a/../../b", "self://", "  "} {
		if _, ok := ResolveChainPointer(p, roots); ok {
			t.Fatalf("指针 %q 应拒绝（穿越/绝对路径/空）", p)
		}
	}
	for _, p := range []string{"core://concepts/x.md", "self://scheme/W/validate.yaml"} {
		if _, ok := ResolveChainPointer(p, roots); !ok {
			t.Fatalf("指针 %q 应可解析", p)
		}
	}
}

func TestChainPointersOfAndBundleKinds(t *testing.T) {
	spec := map[string]any{
		"conceptRef":  "core://concepts/workflow.md",
		"validateRef": "self://scheme/Workflow/validate.yaml",
		"emptyRef":    "   ",
		"kinds": []any{
			map[string]any{"kind": "Workflow"},
			map[string]any{"kind": "Scheme"},
			"junk",
		},
	}
	refs := ChainPointersOf(spec)
	if len(refs) != 2 {
		t.Fatalf("refs=%v want 2 项（缺席/空白不入表）", refs)
	}
	kinds := BundleChainBundleKinds(spec)
	if len(kinds) != 2 || kinds[0] != "Scheme" || kinds[1] != "Workflow" {
		t.Fatalf("kinds=%v want [Scheme Workflow]", kinds)
	}
	if ChainPointersOf(nil) != nil {
		t.Fatal("空 spec=零指针")
	}
}
