package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// #334 验收④：分支 commit 被 Relations.Commits 识别（zero-commit-gap 不误判已落码链）。
// collectBranchCommits 已在 service 桥挂接；本测试锁住「分支词形 + 真实文件 + main 差集」口径。
func Test334CollectBranchCommitsRecognizesBranch(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir}, args...)...)
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q")
	git("config", "user.email", "test@example.com")
	git("config", "user.name", "test")
	git("checkout", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("init\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "init")
	git("checkout", "-q", "-b", "agent/issue-334")
	if err := os.WriteFile(filepath.Join(dir, "fix334.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "fix: 记忆插入面去重 #334")

	commits := collectBranchCommits(filepath.Dir(dir), filepath.Base(dir), "334", "")
	if len(commits) != 1 {
		t.Fatalf("分支 commit 未被识别: %+v", commits)
	}
	c := commits[0]
	if c.Branch != "agent/issue-334" || c.Repo != filepath.Base(dir) {
		t.Fatalf("分支/repo 词形不符: %+v", c)
	}
	if c.Short == "" || !strings.Contains(c.Message, "#334") {
		t.Fatalf("sha/message 缺失: %+v", c)
	}
	joined := fmt.Sprint(c.Files)
	if !strings.Contains(joined, "fix334.go") {
		t.Fatalf("changedFiles 未挂入 Relations.Commits: %+v", c)
	}
	// main 视角零 diff → 提取应为空（诚实缺席，不冒充已落码）。
	git("checkout", "-q", "main")
	if got := collectBranchCommits(filepath.Dir(dir), filepath.Base(dir), "999", ""); len(got) != 0 {
		t.Fatalf("缺席分支不应凭空造 commit: %+v", got)
	}
}
