// singlelock_test.go —— #361 死 pid 残留锁验收（stale 备注可抢 / 优雅退出清备注 / 活锁不双跑）。
package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestSingleInstanceStalePidDoesNotBlockAcquire(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cored.lock")
	if err := os.WriteFile(path, []byte("99999999\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	release, err := acquireSingleInstance(path)
	if err != nil {
		t.Fatalf("SIGKILL 残留死 pid 不应阻止抢锁: %v", err)
	}
	defer release()
	buf, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := strconv.Itoa(os.Getpid()); strings.TrimSpace(string(buf)) != want {
		t.Fatalf("stale pid 未覆盖为本进程 pid：got=%q want=%q", strings.TrimSpace(string(buf)), want)
	}
}

func TestSingleInstanceReleaseClearsPidAndAllowsReacquire(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cored.lock")
	release, err := acquireSingleInstance(path)
	if err != nil {
		t.Fatal(err)
	}
	buf, _ := os.ReadFile(path)
	if strings.TrimSpace(string(buf)) != strconv.Itoa(os.Getpid()) {
		t.Fatalf("抢锁后未写入本进程 pid：%q", buf)
	}
	release() // 模拟 SIGTERM 优雅退场的 defer release()
	buf, err = os.ReadFile(path)
	if err != nil {
		t.Fatalf("release 不应删 inode（与后续抢锁者竞态）：%v", err)
	}
	if strings.TrimSpace(string(buf)) != "" {
		t.Fatalf("优雅退出后 pid 备注应清空：%q", buf)
	}
	release2, err := acquireSingleInstance(path)
	if err != nil {
		t.Fatalf("release 后应可重新抢锁: %v", err)
	}
	release2()
}

func TestSingleInstanceSecondAcquireRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cored.lock")
	release, err := acquireSingleInstance(path)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	_, err = acquireSingleInstance(path)
	if err == nil || !strings.Contains(err.Error(), "已有实例在跑") {
		t.Fatalf("同目录第二实例应被拒绝，got=%v", err)
	}
}
