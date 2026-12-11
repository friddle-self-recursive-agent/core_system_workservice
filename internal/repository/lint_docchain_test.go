// lint_docchain_test.go —— R-TYPE-4 存量面警告闸测试：断裂检出、缺席≠断裂、两词形、
// 非 Scheme 对象零卷入；警告与主 findings 分列（P1 不阻断语义）。
package repository

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLintDocChainTable(t *testing.T) {
	root := t.TempDir()
	core := t.TempDir()
	mk := func(base, rel, body string) {
		p := filepath.Join(base, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk(core, "concepts/workflow.md", "# workflow")
	mk(root, "core/scheme.yaml", `apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  conceptRef: core://concepts/workflow.md
  docRef: self://scheme/Workflow/scheme.doc.md
  validateRef: self://scheme/Workflow/ghost-validate.yaml
  kinds: [{kind: Workflow, storage: "x/<name>.yaml"}]
`)
	mk(root, "core/scopes/dev.yaml", `kind: Scope
metadata: {name: dev}
spec: {name: dev}
`) // 非 Scheme 对象零卷入

	t.Run("断裂检出+缺席不报+两词形", func(t *testing.T) {
		// self:// 目标缺席一条（ghost-validate.yaml）→ 恰一警告；conceptRef core:// 命中零警告；
		// docRef 指向 md 文件不在 walk 域但文件在盘=命中零警告。
		mkDocsTarget := filepath.Join(root, "scheme", "Workflow", "scheme.doc.md")
		if err := os.MkdirAll(filepath.Dir(mkDocsTarget), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(mkDocsTarget, []byte("# doc"), 0o644); err != nil {
			t.Fatal(err)
		}
		warns, err := LintDocChain(root, core)
		if err != nil {
			t.Fatalf("LintDocChain: %v", err)
		}
		if len(warns) != 1 {
			t.Fatalf("warnings=%v want 恰 1（validateRef 断裂）", warns)
		}
		if warns[0].Code != "chain" || warns[0].Path != "core/scheme.yaml" {
			t.Fatalf("warning=%+v", warns[0])
		}
	})
	t.Run("指针全缺席=零警告", func(t *testing.T) {
		root2 := t.TempDir()
		mk(root2, "core/scheme.yaml", "kind: Scheme\nmetadata: {name: default}\nspec: {version: core/v1, kinds: [{kind: W, storage: \"x/<name>.yaml\"}]}\n")
		warns, err := LintDocChain(root2, core)
		if err != nil || len(warns) != 0 {
			t.Fatalf("缺席≠断裂: warns=%v err=%v", warns, err)
		}
	})
	t.Run("core 仓根缺席=core 词形判不了零误报", func(t *testing.T) {
		// self:// 断裂仍判（docsRoot 在场）；core:// 断裂因根缺席不误报（判不了的不判）。
		root3 := t.TempDir()
		mk(root3, "core/scheme.yaml", "kind: Scheme\nmetadata: {name: default}\nspec: {version: core/v1, conceptRef: \"core://concepts/ghost.md\", kinds: [{kind: W, storage: \"x/<name>.yaml\"}]}\n")
		warns, err := LintDocChain(root3, "")
		if err != nil || len(warns) != 0 {
			t.Fatalf("根缺席应零误报: warns=%v err=%v", warns, err)
		}
	})
}
