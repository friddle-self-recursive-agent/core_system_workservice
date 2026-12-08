// gitlanded_349_test.go —— #349 跨仓落地校验口径：仓名与本机检出目录不同名时
// （如远端 core_system 对应本地 core_design），由 --code-repo 映射给出真值，
// 不再用裸名拼路径把声明 commit 误判「不可查」。
package approvaldiff

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git349(t *testing.T, dir string, args ...string) string {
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

func TestResolveRepoDirCodeRepoMapping349(t *testing.T) {
	defer SetRepoDirResolver(nil) // 全局单点：测试间互不污染

	root := t.TempDir()
	alias := filepath.Join(root, "core_design")
	if err := os.MkdirAll(alias, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CORE_DEV_ROOT", root)

	// 映射缺席：回落 CORE_DEV_ROOT/<repo> 约定（存量零翻转；目录需在案）。
	if err := os.MkdirAll(filepath.Join(root, "core_system_instance"), 0o755); err != nil {
		t.Fatal(err)
	}
	if dir, ok := ResolveRepoDir("core_system_instance"); !ok || dir != filepath.Join(root, "core_system_instance") {
		t.Fatalf("缺省解析异常: dir=%q ok=%v", dir, ok)
	}

	// 映射在案：仓名 core_system → 本地 core_design 目录（不同名仓不再不可查）。
	SetRepoDirResolver(func(repo string) (string, bool) {
		if repo == "core_system" {
			return alias, true
		}
		return repoDir(repo)
	})
	if dir, ok := ResolveRepoDir("core_system"); !ok || dir != alias {
		t.Fatalf("仓名→检出目录覆写未生效: dir=%q ok=%v", dir, ok)
	}

	// 映射在案但目录不存在：显式缺口，不回退裸名拼路径冒充该仓检出。
	SetRepoDirResolver(func(string) (string, bool) { return "", false })
	if dir, ok := ResolveRepoDir("ghost"); ok || dir != "" {
		t.Fatalf("映射目录缺席应显式缺口: dir=%q ok=%v", dir, ok)
	}
}

func TestCommitLandStateViaCodeRepoMapping349(t *testing.T) {
	defer SetRepoDirResolver(nil)

	root := t.TempDir()
	alias := filepath.Join(root, "core_design")
	if err := os.MkdirAll(alias, 0o755); err != nil {
		t.Fatal(err)
	}
	git349(t, alias, "init", "-q")
	if err := os.WriteFile(filepath.Join(alias, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	git349(t, alias, "add", "-A")
	git349(t, alias, "commit", "-qm", "init")
	sha := git349(t, alias, "rev-parse", "HEAD")
	git349(t, alias, "update-ref", "refs/remotes/origin/main", sha)

	// 只给仓名→目录覆写（DEFAULT 约定目录下并无 core_system 检出）。
	SetRepoDirResolver(func(repo string) (string, bool) {
		if repo == "core_system" {
			return alias, true
		}
		return repoDir(repo)
	})
	landed, checked := commitLandState(context.Background(), "core_system", sha)
	if !checked || !landed {
		t.Fatalf("跨仓落地校验应 checked+landed（覆写仓 core_system→%s），得 landed=%v checked=%v", alias, landed, checked)
	}
}
