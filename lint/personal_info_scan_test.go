// personal_info_scan_test.go —— R-PUB-1 公开性扫描排除清单用例（#320）：
//  1. 备份产物目录（*.bak-*，如历史构建备份 dist.bak-pre313）默认被排除——产物内的历史
//     地址/邮箱不是源码可修项，命中即 verify 每拍复现、retry 预算白耗（#320 病灶）；
//  2. 排除清单可用 PUB_SCAN_EXCLUDE_DIRS 整体覆盖（可配置默认清单，不硬编码单一路径）；
//  3. 排除不豁免源码面——同词形落在普通源码目录仍命中。
//
// 机械判定：真跑 lint/personal-info.sh（子进程，退出码 0=干净 1=命中——脚本自身契约）。
package lint

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// scriptPath 被测脚本锚（runtime.Caller 定位——不依赖测试 cwd）。
func scriptPath(t *testing.T) string {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件路径")
	}
	return filepath.Join(filepath.Dir(thisFile), "personal-info.sh")
}

// runPersonalInfo 执行脚本：返回 (stdout, 是否命中)——退出 1=命中（脚本契约），其余退出码=执行异常。
func runPersonalInfo(t *testing.T, dir string, env ...string) (string, bool) {
	t.Helper()
	cmd := exec.Command("sh", scriptPath(t), dir)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return string(out), true // 命中=契约内词形
		}
		t.Fatalf("脚本执行异常: %v\n%s", err, out)
	}
	return string(out), false
}

const testHitAddr = "maintainer@example.invalid" // 仅 RFC5322 词形样例——非真实地址

// Test1BackupArtifactDirExcluded 备份产物目录默认排除（#320）：dist.bak-pre313/version.json
// 含个人邮箱词形 → 扫描干净（退出 0）；同词形落源码目录仍命中（排除不豁免源码面）。
func Test1BackupArtifactDirExcluded(t *testing.T) {
	repo := t.TempDir()
	bak := filepath.Join(repo, "web", "dist.bak-pre313")
	if err := os.MkdirAll(bak, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bak, "version.json"),
		[]byte(`{"contact":"`+testHitAddr+`"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, hit := runPersonalInfo(t, repo)
	if hit {
		t.Fatalf("备份产物目录应默认排除（#320 病灶），得命中输出: %s", out)
	}
	if !strings.Contains(out, "通过") {
		t.Fatalf("退出 0 应为通过词形，得: %s", out)
	}

	// 对照：同词形落源码面（docs/）仍命中——排除清单不弱化规则本身。
	if err := os.MkdirAll(filepath.Join(repo, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "docs", "a.md"),
		[]byte("联系 "+testHitAddr+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, hit = runPersonalInfo(t, repo); !hit {
		t.Fatalf("源码目录同词形应仍命中，得干净输出: %s", out)
	}
	if !strings.Contains(out, "R-PUB-1 命中") {
		t.Fatalf("命中输出应含「R-PUB-1 命中」词形，得: %s", out)
	}
}

// Test2ExcludeListOverridable 排除清单可配置：PUB_SCAN_EXCLUDE_DIRS 整体替换默认清单——
// 覆盖为不含 *.bak-* 后备份产物目录恢复受检（命中）；再显式排除该目录则豁免生效。
func Test2ExcludeListOverridable(t *testing.T) {
	repo := t.TempDir()
	bak := filepath.Join(repo, "web", "dist.bak-pre313")
	if err := os.MkdirAll(bak, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bak, "version.json"),
		[]byte(`{"contact":"`+testHitAddr+`"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "secret"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "secret", "notes.md"),
		[]byte("联系 "+testHitAddr+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 覆盖清单=只排除 secret 与 .git：备份产物目录恢复受检（命中，退出 1）。
	if out, hit := runPersonalInfo(t, repo, "PUB_SCAN_EXCLUDE_DIRS=secret .git"); !hit {
		t.Fatalf("覆盖清单后备份产物目录应恢复受检（命中），得干净输出: %s", out)
	}
	// 默认清单 + 追加显式排除备份目录 → 干净（清单整体可配，含新增自定义目录）。
	if out, hit := runPersonalInfo(t, repo, "PUB_SCAN_EXCLUDE_DIRS=secret .git dist.bak-pre313"); hit {
		t.Fatalf("显式排除备份目录后应干净，得命中输出: %s", out)
	}
}
