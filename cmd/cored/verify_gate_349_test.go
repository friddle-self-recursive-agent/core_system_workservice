// verify_gate_349_test.go —— #349 跨仓验证口径：外部修复声明 commit 的实证必须
// 在**声明所属仓**的对象库查并在该仓检出上跑 audit；仓库名与本地目录不同名时
// （远端 core_system → 本地 core_design）由 --code-repo 映射给真值，不误判不可查。
package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/approvaldiff"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// recordAuditConnector 只记录 audit 被审目录，恒定零发现（验证路由而非规则执行）。
type recordAuditConnector struct{ targets []string }

func (c *recordAuditConnector) Type() string                { return "codeaudit-record" }
func (c *recordAuditConnector) Version() string             { return "v0" }
func (c *recordAuditConnector) Ops() []string               { return []string{"audit"} }
func (c *recordAuditConnector) Probe(context.Context) error { return nil }
func (c *recordAuditConnector) Invoke(_ context.Context, _ string, params []byte) ([]byte, error) {
	var req struct {
		Target string `json:"target"`
	}
	_ = json.Unmarshal(params, &req)
	c.targets = append(c.targets, req.Target)
	return []byte(`{"ok":true,"auditId":"a349","findings":[],"unbound":[]}`), nil
}

func git349v(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_PAGER=cat",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v 失败: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestCodeRepoDirResolver349(t *testing.T) {
	root := t.TempDir()
	alias := filepath.Join(root, "core_design")
	if err := os.MkdirAll(alias, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CORE_DEV_ROOT", root)
	resolver := codeRepoDirResolver(map[string]string{"core_system": alias})

	// 映射在案且目录存在：取映射真值（仓名与目录不同名）。
	if dir, ok := resolver("core_system"); !ok || dir != alias {
		t.Fatalf("映射解析异常: dir=%q ok=%v", dir, ok)
	}
	// 映射缺席：回落 CORE_DEV_ROOT/<repo> 约定（目录需在案）。
	if err := os.MkdirAll(filepath.Join(root, "core_system_instance"), 0o755); err != nil {
		t.Fatal(err)
	}
	if dir, ok := resolver("core_system_instance"); !ok || dir != filepath.Join(root, "core_system_instance") {
		t.Fatalf("缺省回落异常: dir=%q ok=%v", dir, ok)
	}
	// 映射在案但目录缺席：显式缺口，不回退裸名拼路径。
	bad := codeRepoDirResolver(map[string]string{"core_system": filepath.Join(root, "absent")})
	if dir, ok := bad("core_system"); ok || dir != "" {
		t.Fatalf("映射目录缺席应显式缺口: dir=%q ok=%v", dir, ok)
	}
}

func TestExtFixVerifyCommitAuditsOwningRepo349(t *testing.T) {
	defer approvaldiff.SetRepoDirResolver(nil)

	root := t.TempDir()
	globalTarget := filepath.Join(root, "core_system_workservice") // --verify-target 指向 cored 自身仓
	ownRepo := filepath.Join(root, "core_design")                  // 声明 commit 实际所属仓
	for _, d := range []string{globalTarget, ownRepo} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	git349v(t, ownRepo, "init", "-q")
	if err := os.WriteFile(filepath.Join(ownRepo, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	git349v(t, ownRepo, "add", "-A")
	git349v(t, ownRepo, "commit", "-qm", "init")
	sha := git349v(t, ownRepo, "rev-parse", "HEAD")

	rec := &recordAuditConnector{}
	g := &verifyGate{cfg: verifyGateConfig{
		sch:    &scheme.Scheme{Source: filepath.Join(root, "scheme.yaml")},
		target: globalTarget,
	}, conn: rec}
	approvaldiff.SetRepoDirResolver(codeRepoDirResolver(map[string]string{"core_system": ownRepo}))

	ok, note, checked := extFixVerifyCommit(g)(context.Background(), "friddle-self-recursive-agent/core_system", sha)
	if !checked {
		t.Fatalf("跨仓 commit 应可实证（--code-repo 映射已给真目录），note=%q", note)
	}
	if !ok {
		t.Fatalf("零发现 audit 应绿，note=%q", note)
	}
	if len(rec.targets) != 1 {
		t.Fatalf("audit 应恰好一次，得 %d 次: %v", len(rec.targets), rec.targets)
	}
	if rec.targets[0] != ownRepo {
		t.Fatalf("audit 被审目录应=声明所属仓 %q，得 %q（全局 --verify-target %q 不可冒充）", ownRepo, rec.targets[0], globalTarget)
	}
}
