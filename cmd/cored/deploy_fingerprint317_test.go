// deploy_fingerprint317_test.go —— #317 部署面指纹对账锚测（临时目录夹具，不碰真 HOME/bin）。
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// write317 夹具：目录里落一枚内容确定的宿主件。
func write317(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o755); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// fmtLogf317 测试 logf：与生产面 Fprintf 同词形（格式化占位，防断言对不上真实输出）。
func fmtLogf317(log *strings.Builder) func(string, ...any) {
	return func(f string, a ...any) {
		log.WriteString(fmt.Sprintf(f, a...) + "\n")
	}
}

// TestDeployFingerprint317Match 两侧一致 → drifted=false 且逐文件一致词形在账。
func TestDeployFingerprint317Match(t *testing.T) {
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "bin")
	repo := filepath.Join(tmp, "repo")
	for _, name := range deployFingerprintArtifacts317 {
		write317(t, bin, name, "content:"+name)
		write317(t, repo, name, "content:"+name)
	}
	var log strings.Builder
	if fingerprint317Report(fmtLogf317(&log), bin, repo) {
		t.Fatalf("两侧一致期望 drifted=false，得 true\n日志:\n%s", log.String())
	}
	out := log.String()
	for _, name := range deployFingerprintArtifacts317 {
		if !strings.Contains(out, name) || !strings.Contains(out, "一致") {
			t.Fatalf("对账日志缺 %s 一致词形:\n%s", name, out)
		}
	}
}

// TestDeployFingerprint317Drift 三种缺口各一（热改漂移/部署面缺席/仓内缺席）→ drifted=true
// 且各判定词形与收口指引词形在账。
func TestDeployFingerprint317Drift(t *testing.T) {
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "bin")
	repo := filepath.Join(tmp, "repo")
	for _, name := range deployFingerprintArtifacts317 {
		write317(t, bin, name, "content:"+name)
		write317(t, repo, name, "content:"+name)
	}
	write317(t, bin, "service-session.mjs", "热改版词形（部署侧手工演化）")
	if err := os.Remove(filepath.Join(bin, "task-spawn.sh")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(repo, "ignite-loop.sh")); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	if !fingerprint317Report(fmtLogf317(&log), bin, repo) {
		t.Fatalf("三种缺口期望 drifted=true，得 false\n日志:\n%s", log.String())
	}
	out := log.String()
	if !strings.Contains(out, "代际漂移") || !strings.Contains(out, "deploy=") || !strings.Contains(out, "repo=") {
		t.Fatalf("对账日志缺漂移对账词形:\n%s", out)
	}
	if !strings.Contains(out, "部署面缺席") || !strings.Contains(out, "install.sh") {
		t.Fatalf("对账日志缺部署面缺席安装指引词形:\n%s", out)
	}
	if !strings.Contains(out, "仓内缺席") || !strings.Contains(out, "先补仓") {
		t.Fatalf("对账日志缺仓内缺席补仓词形:\n%s", out)
	}
	if !strings.Contains(out, "单一权威源") {
		t.Fatalf("对账日志缺权威源收口词形:\n%s", out)
	}
}

// TestDeployFingerprint317Skip 仓目录不可解析 → 对账跳过零翻转（不阻断启动），日志显式词形。
// 走显式 env 覆盖词指向空目录（生产同词形杠杆 CORE_SYSTEM_HOST_ARTIFACTS_REPO_DIR）+ HOME
// 指向空夹具——两侧目录实体缺席=矩阵「两侧均缺席」词形；env 指向不可解析路径则走包装层跳过词。
func TestDeployFingerprint317Skip(t *testing.T) {
	tmp := t.TempDir()
	empty := filepath.Join(tmp, "empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CORE_SYSTEM_HOST_ARTIFACTS_REPO_DIR", empty)
	t.Setenv("HOME", tmp)
	// HOME=tmp → 部署面 ~/bin 不存在；repoDir=empty 目录 → 仓面缺席。矩阵=两侧均缺席，
	// drifted=true 但对账本身完成（不是跳过）——本锚锁包装层不阻断语义。
	var log strings.Builder
	if !checkDeployFingerprint317(fmtLogf317(&log)) {
		t.Fatalf("两侧均缺席期望 drifted=true（对账完成非跳过）\n日志:\n%s", log.String())
	}
	if !strings.Contains(log.String(), "两侧均缺席") {
		t.Fatalf("缺两侧均缺席词形:\n%s", log.String())
	}
	// env 指向不存在路径 → 包装层显式跳过词形（不猜路径不阻断）。
	t.Setenv("CORE_SYSTEM_HOST_ARTIFACTS_REPO_DIR", filepath.Join(tmp, "缺席目录"))
	log.Reset()
	if checkDeployFingerprint317(fmtLogf317(&log)) {
		t.Fatalf("仓目录不可解析期望跳过返回 false（不阻断）\n日志:\n%s", log.String())
	}
	if !strings.Contains(log.String(), "指纹对账跳过") {
		t.Fatalf("缺跳过词形:\n%s", log.String())
	}
}
