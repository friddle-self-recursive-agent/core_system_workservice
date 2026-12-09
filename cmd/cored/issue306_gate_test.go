package main

// issue #306 回归锚——R-DOC-6/R-DOC-8 checker 引用链断（lint-json-bridge.sh 在 cmd/cored/
// 不在 verify-target 根，cwd 相对词形每拍 exec exit 2 → 同 findings 三拍超预算）：
// ①桥定位锚可执行文件目录（部署约定「同目录部署」），cwd 无桥不再断链；
// ②脚本/桥缺席=显式「checker 脚本缺失」warn finding 并跳过该 checker（不空转重试）；
// ③lintTemplate 对桥缺席返空模板（引用落 unbound，不冒充可执行）。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// docScheme 带 R-DOC-6 code 行的 scheme（与 internal/setup/default_scheme.yaml ruleChecks 同词形）。
func docScheme(schemeDir string) *scheme.Scheme {
	return &scheme.Scheme{
		Source: filepath.Join(schemeDir, "scheme.yaml"),
		Spec: scheme.SpecBody{Runtime: map[string]any{
			"ruleChecks": []any{
				map[string]any{"ruleId": "R-DOC-6", "mode": "code",
					"checker": "lint/metadatainfo.sh", "targets": []any{"docs"}, "severity": "error"},
			},
		}},
	}
}

// TestIssue306BridgeAnchorExecutableDir 桥在可执行文件目录、cwd 无桥 → 模板仍注册且指向
// exe 侧桥（#306 病灶回归锚：verify-target 根为 cwd 时桥不再解析到根下的不存在路径）。
func TestIssue306BridgeAnchorExecutableDir(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("os.Executable 不可用: %v", err)
	}
	exeDir := filepath.Dir(exe)
	bridge := filepath.Join(exeDir, lintJSONBridge)
	if _, err := os.Stat(bridge); err != nil {
		// go test 二进制旁通常无桥——落一份（测试结束不移除：同目录部署词形的静态伴生件）。
		src, err := os.ReadFile(filepath.Join("lint-json-bridge.sh"))
		if err != nil {
			t.Fatalf("仓内桥不可达: %v", err)
		}
		if err := os.WriteFile(bridge, src, 0o755); err != nil {
			t.Fatalf("桥落 exe 侧失败: %v", err)
		}
	}
	root := t.TempDir()
	schemeDir := writeLintScripts(t, root, "metadatainfo.sh")
	// cwd 切到无桥的空目录（模拟 115 verify-target 根）。
	t.Chdir(t.TempDir())

	cfg := verifyGateConfig{sch: docScheme(schemeDir), schemeDir: schemeDir}
	tmpl := lintTemplate(cfg, "metadatainfo.sh")
	if tmpl == "" {
		t.Fatal("桥缺席误判（exe 侧桥未被锚定——#306 引用链仍断）")
	}
	if !strings.HasPrefix(tmpl, "sh "+bridge+" ") {
		t.Fatalf("模板未锚 exe 侧桥: %s", tmpl)
	}
}

// TestIssue306BridgeMissingExplicitFinding 桥全缺席 → lintTemplate 空模板（不注册）+
// preflight 合成「checker 脚本缺失」warn finding（跳过该 checker，不再生成 exec 失败 error）。
func TestIssue306BridgeMissingExplicitFinding(t *testing.T) {
	root := t.TempDir()
	schemeDir := writeLintScripts(t, root, "metadatainfo.sh")
	// cwd 无桥 + exe 侧桥临时改名（本测试独占进程，恢复由 defer 承担）。
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("os.Executable 不可用: %v", err)
	}
	bridge := filepath.Join(filepath.Dir(exe), lintJSONBridge)
	hadBridge := false
	if _, err := os.Stat(bridge); err == nil {
		hadBridge = true
		if err := os.Rename(bridge, bridge+".issue306bak"); err != nil {
			t.Fatalf("桥暂蔽失败: %v", err)
		}
		defer func() {
			if hadBridge {
				os.Rename(bridge+".issue306bak", bridge)
			}
		}()
	}
	t.Chdir(t.TempDir()) // 无桥 cwd

	cfg := verifyGateConfig{sch: docScheme(schemeDir), schemeDir: schemeDir}
	if tmpl := lintTemplate(cfg, "metadatainfo.sh"); tmpl != "" {
		t.Fatalf("桥缺席仍注册模板（冒充可执行）: %s", tmpl)
	}
	vg := newVerifyGate(verifyGateConfig{sch: docScheme(schemeDir), target: root, schemeDir: schemeDir})
	if vg == nil {
		t.Fatal("gate 未装配")
	}
	kept, missing := vg.preflightMissingCheckers(vg.cfg.ruleCheckChecks())
	if len(kept) != 0 {
		t.Fatalf("缺席 checker 未被剔除送审集: %+v", kept)
	}
	if len(missing) != 1 {
		t.Fatalf("期望恰好一条缺失 finding，得 %d: %+v", len(missing), missing)
	}
	mf := missing[0]
	if mf.Severity != "warn" {
		t.Fatalf("缺失词形应为 warn（不触发修复循环空转）: %+v", mf)
	}
	if !strings.Contains(mf.Message, "checker 脚本缺失") {
		t.Fatalf("缺失词形不符（期望「checker 脚本缺失」）: %+v", mf)
	}
	if mf.Rule != "R-DOC-6" {
		t.Fatalf("缺失 finding 未回锚 ruleId: %+v", mf)
	}
}

// TestIssue306ScriptMissingExplicitFinding 脚本缺席（桥在）→ 「checker 脚本缺失」warn
// finding 指向缺席脚本路径，checker 不送审（#306 防回归②——脚本面缺席同词形显式化）。
func TestIssue306ScriptMissingExplicitFinding(t *testing.T) {
	root := t.TempDir()
	schemeDir := writeLintScripts(t, root) // lint/ 目录在、metadatainfo.sh 不落
	// 确保桥可达（cwd 侧落真桥——与既有 eng7 测试同构）。
	src, err := os.ReadFile(filepath.Join("lint-json-bridge.sh"))
	if err != nil {
		t.Fatalf("桥脚本不可达: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("os.Executable 不可用: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(exe), lintJSONBridge)); err != nil {
		if err := os.WriteFile(filepath.Join(filepath.Dir(exe), lintJSONBridge), src, 0o755); err != nil {
			t.Fatalf("桥落 exe 侧失败: %v", err)
		}
	}

	vg := newVerifyGate(verifyGateConfig{sch: docScheme(schemeDir), target: root, schemeDir: schemeDir})
	if vg == nil {
		t.Fatal("gate 未装配")
	}
	kept, missing := vg.preflightMissingCheckers(vg.cfg.ruleCheckChecks())
	if len(kept) != 0 || len(missing) != 1 {
		t.Fatalf("剔除/合成词形不符: kept=%d missing=%+v", len(kept), missing)
	}
	if missing[0].Severity != "warn" || !strings.Contains(missing[0].Message, "checker 脚本缺失") ||
		!strings.Contains(missing[0].File, "metadatainfo.sh") {
		t.Fatalf("缺失词形/路径锚不符: %+v", missing[0])
	}
}

// TestIssue306NoExecFailureSpam 端到端：桥缺席时 Verify 全程不产生「执行失败」error
// finding（三拍预算不再被同词形 error 吃满），缺失以单条 warn finding 收口。
func TestIssue306NoExecFailureSpam(t *testing.T) {
	root := t.TempDir()
	schemeDir := writeLintScripts(t, root, "metadatainfo.sh")
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("os.Executable 不可用: %v", err)
	}
	bridge := filepath.Join(filepath.Dir(exe), lintJSONBridge)
	hadBridge := false
	if _, err := os.Stat(bridge); err == nil {
		hadBridge = true
		if err := os.Rename(bridge, bridge+".issue306bak"); err != nil {
			t.Fatalf("桥暂蔽失败: %v", err)
		}
		defer func() {
			if hadBridge {
				os.Rename(bridge+".issue306bak", bridge)
			}
		}()
	}
	t.Chdir(t.TempDir())

	vg := newVerifyGate(verifyGateConfig{sch: docScheme(schemeDir), target: root, schemeDir: schemeDir})
	verdict := vg.Verify(workflow.RunRecord{Workflow: "wf-306", Run: 1})
	if verdict.OK {
		t.Fatal("桥缺席应不 OK（unbound 显式失败，不冒充零发现）")
	}
	for _, f := range verdict.Findings {
		if strings.Contains(f.Message, "执行失败") {
			t.Fatalf("仍产生执行失败 error finding（#306 空转词形未消）: %+v", f)
		}
	}
}
