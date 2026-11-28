// verify_gate_test.go —— Verify gate 装配面回归（issue #50：scheme ruleChecks 已注册
// R-ENG-7→lint/max-file-lines.sh 但模板未装配→resolveChecks 判 unbound→恒卡 Verify）。
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// writeLintScripts 在 <root>/lint/ 下落若干恒零发现脚本（stdout findings JSON，exit 0），
// 模拟部署侧 core_system/lint/*.sh 净入脚本；返回 schemeDir 供 verifyGateConfig 装配。
func writeLintScripts(t *testing.T, root string, names ...string) string {
	t.Helper()
	schemeDir := filepath.Join(root, "scheme")
	lintDir := filepath.Join(root, "lint")
	for _, d := range []string{schemeDir, lintDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := "#!/bin/sh\necho '{\"findings\":[]}'\nexit 0\n"
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(lintDir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return schemeDir
}

// TestLintTemplateRegistryAutoRegisters 校验 lint 模板注册表按目录自动装配：旧硬编码两张
// 之外的 max-file-lines.sh / single-scheme.sh 一并注册，新增脚本零代码接入，非 .sh 不注册。
func TestLintTemplateRegistryAutoRegisters(t *testing.T) {
	root := t.TempDir()
	names := []string{
		"personal-info.sh", "metadatainfo.sh", "max-file-lines.sh",
		"single-scheme.sh", "future-lint.sh",
	}
	schemeDir := writeLintScripts(t, root, names...)
	if err := os.WriteFile(filepath.Join(root, "lint", "README.md"), []byte("notes"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := verifyGateConfig{
		sch:       &scheme.Scheme{Source: filepath.Join(schemeDir, "scheme.yaml")},
		target:    root,
		schemeDir: schemeDir,
	}
	reg := lintTemplateRegistry(cfg)
	for _, name := range names {
		ref := "lint/" + name
		tmpl, ok := reg[ref]
		if !ok {
			t.Errorf("lint 模板未注册: %s", ref)
			continue
		}
		if !strings.Contains(tmpl, name) || !strings.HasSuffix(tmpl, "{target}") {
			t.Errorf("模板词形异常: %s=%q", ref, tmpl)
		}
	}
	if _, ok := reg["lint/README.md"]; ok {
		t.Error("非 .sh 文件不应注册为 lint 模板")
	}
}

// TestNewVerifyGateRuleChecksBound 端到端校验：scheme ruleChecks 的 max-file-lines 行经
// 装配后 resolveChecks 不再判 unbound（audit checks 含该行且可执行，恒零发现→放行）。
func TestNewVerifyGateRuleChecksBound(t *testing.T) {
	root := t.TempDir()
	schemeDir := writeLintScripts(t, root, "max-file-lines.sh", "single-scheme.sh")
	targetDir := filepath.Join(root, "target")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}

	sch := &scheme.Scheme{
		Source: filepath.Join(schemeDir, "scheme.yaml"),
		Spec: scheme.SpecBody{Runtime: map[string]any{
			"ruleChecks": []any{
				map[string]any{
					"ruleId": "R-ENG-7", "mode": "code",
					"checker": "lint/max-file-lines.sh", "severity": "error",
				},
			},
		}},
	}
	vg := newVerifyGate(verifyGateConfig{sch: sch, target: targetDir, schemeDir: schemeDir})
	if vg == nil {
		t.Fatal("gate 未装配")
	}
	verdict := vg.Verify(workflow.RunRecord{Workflow: "w", Run: 1})
	if verdict.Unbound != 0 {
		t.Fatalf("max-file-lines 仍落 unbound（装配断裂）: %+v", verdict)
	}
	if !verdict.OK {
		t.Fatalf("恒零发现脚本应放行，得到: %+v", verdict)
	}
}
