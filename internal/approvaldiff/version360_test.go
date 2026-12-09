// version360_test.go —— #360 修法方向②③回归锚测：close 前置产线版本校验
// （VersionCoversFix：同 commit / 祖先 / 落后 / unknown / 无法判定）与
// DeployEvidence360 实证单点（deploy 事件优先、version-probe 兜底、全缺席=不冒充）。
package approvaldiff

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// initRepo360 建最小真 git 仓：main 上 base→fix→later 三点线性历史。
func initRepo360(t *testing.T) (dir, base, fix, later string) {
	t.Helper()
	dir = t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "f.txt"), []byte("base"), 0o644)
	git("add", ".")
	git("commit", "-qm", "base")
	base = git("rev-parse", "HEAD")
	os.WriteFile(filepath.Join(dir, "f.txt"), []byte("fix"), 0o644)
	git("commit", "-aqm", "fix")
	fix = git("rev-parse", "HEAD")
	os.WriteFile(filepath.Join(dir, "f.txt"), []byte("later"), 0o644)
	git("commit", "-aqm", "later")
	later = git("rev-parse", "HEAD")
	return dir, base, fix, later
}

func withRepo360(t *testing.T, dir string) {
	t.Helper()
	SetRepoDirResolver(func(string) (string, bool) { return dir, true })
	t.Cleanup(func() { SetRepoDirResolver(nil) })
}

func TestVersionCoversFix360(t *testing.T) {
	dir, base, fix, later := initRepo360(t)
	withRepo360(t, dir)
	ctx := context.Background()

	// 同 commit=覆盖。
	if c, ch := VersionCoversFix(ctx, "r", fix, fix); !c || !ch {
		t.Fatalf("同 commit 应覆盖: covered=%v checked=%v", c, ch)
	}
	// 短 sha 同 commit 词形（sameCommit360）。
	if c, ch := VersionCoversFix(ctx, "r", fix[:7], fix); !c || !ch {
		t.Fatalf("短 sha 同 commit 应覆盖: covered=%v checked=%v", c, ch)
	}
	// 产线在修复之后（祖先）=覆盖。
	if c, ch := VersionCoversFix(ctx, "r", later, fix); !c || !ch {
		t.Fatalf("祖先应覆盖: covered=%v checked=%v", c, ch)
	}
	// 产线在修复之前（落后）=checked 且不覆盖。
	if c, ch := VersionCoversFix(ctx, "r", base, fix); c || !ch {
		t.Fatalf("落后应判定未覆盖: covered=%v checked=%v", c, ch)
	}
	// unknown=无法判定（checked=false，不冒充）。
	if c, ch := VersionCoversFix(ctx, "r", "unknown", fix); c || ch {
		t.Fatalf("unknown 应无法判定: covered=%v checked=%v", c, ch)
	}
	if c, ch := VersionCoversFix(ctx, "r", "", fix); c || ch {
		t.Fatalf("缺席应无法判定: covered=%v checked=%v", c, ch)
	}
	// 无检出=无法判定。
	SetRepoDirResolver(func(string) (string, bool) { return "", false })
	if c, ch := VersionCoversFix(ctx, "missing_repo_360", later, fix); c || ch {
		t.Fatalf("无检出应无法判定: covered=%v checked=%v", c, ch)
	}
}

func TestDeployEvidence360Precedence(t *testing.T) {
	dir, _, fix, later := initRepo360(t)
	withRepo360(t, dir)
	ctx := context.Background()

	// 无任何证据=不冒充（needs-deploy 挂起）。
	if ok, note := DeployEvidence360(ctx, "r", fix, "", nil); ok || note != "" {
		t.Fatalf("无证据应不冒充: ok=%v note=%q", ok, note)
	}
	// version-probe 兜底命中（产线 commit 已含修复）。
	if ok, note := DeployEvidence360(ctx, "r", fix, later, nil); !ok || !strings.Contains(note, "version-probe") || !strings.Contains(note, "【deploy-evidence】") {
		t.Fatalf("version-probe 应命中: ok=%v note=%q", ok, note)
	}
	// deploy 事件优先于 version-probe（dedup 词形锚定该 commit）。
	runs := &deployRuns360{runs: []workflow.RunRecord{{
		Type: "GhDeployEvent", DedupKey: "gh-deploy:cored:" + fix[:8],
	}}}
	if ok, note := DeployEvidence360(ctx, "r", fix, "", runs); !ok || !strings.Contains(note, "deploy-event:") {
		t.Fatalf("deploy 事件应优先: ok=%v note=%q", ok, note)
	}
}
