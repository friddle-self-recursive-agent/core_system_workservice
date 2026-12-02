package approvaldiff

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestCommitLandStateKillsHungGit #231 回归：commit 落地检查不得因本机 git 卡住而
// 吃掉 batch-judge 的整段预算。假 git=exec sleep，ctx 预算 120ms，必须在 1s 内返回
// checked=false（无法判定），而不是等待子进程/管道自然结束。
func TestCommitLandStateKillsHungGit(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "core_system_workservice"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	git := filepath.Join(bin, "git")
	if err := os.WriteFile(git, []byte("#!/bin/sh\nexec /bin/sleep 5\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CORE_DEV_ROOT", root)
	t.Setenv("PATH", bin)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	start := time.Now()
	landed, checked := commitLandState(ctx, "core_system_workservice", "deadbeef")
	elapsed := time.Since(start)
	if landed || checked {
		t.Fatalf("超时的 git 检查必须返回 checked=false/landed=false，得 landed=%v checked=%v", landed, checked)
	}
	if elapsed > time.Second {
		t.Fatalf("commitLandState 被 hung git 拖住 %s（应受 ctx + WaitDelay 约束）", elapsed)
	}
}

// TestCommitLandStateParsesOriginMain 有界化后正常路径不回归：git 回显 origin/main 即 landed=true。
func TestCommitLandStateParsesOriginMain(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "repo"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	git := filepath.Join(bin, "git")
	if err := os.WriteFile(git, []byte("#!/bin/sh\necho '  origin/main'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CORE_DEV_ROOT", root)
	t.Setenv("PATH", bin)
	landed, checked := commitLandState(context.Background(), "repo", "deadbeef")
	if !checked || !landed {
		t.Fatalf("origin/main 命中应 landed=true checked=true，得 landed=%v checked=%v", landed, checked)
	}
}
