package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/codeaudit"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// writeLintScript 落指定内容的 lint 脚本到 <root>/lint/（其余零发现壳复用 writeLintScripts）。
func writeLintScript(t *testing.T, root, name, body string) {
	t.Helper()
	dir := filepath.Join(root, "lint")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// newEng7Gate R-ENG-7 gate 装配辅助（真实 max-file-lines.sh 命令模板——lint-json-bridge 同链路）。
func newEng7Gate(t *testing.T, sch *scheme.Scheme, schemeDir, target string) *verifyGate {
	t.Helper()
	vg := newVerifyGate(verifyGateConfig{sch: sch, target: target, schemeDir: schemeDir})
	if vg == nil {
		t.Fatal("gate 未装配")
	}
	if _, ok := lintTemplateRegistry(verifyGateConfig{sch: sch, schemeDir: schemeDir})["lint/max-file-lines.sh"]; !ok {
		t.Fatal("max-file-lines 模板未注册（装配断裂）")
	}
	return vg
}

// eng7Scheme 带 R-ENG-7 code 行的 scheme（与 core_design/core/scheme.yaml ruleChecks 同词形）。
func eng7Scheme(schemeDir string) *scheme.Scheme {
	return &scheme.Scheme{
		Source: filepath.Join(schemeDir, "scheme.yaml"),
		Spec: scheme.SpecBody{Runtime: map[string]any{
			"ruleChecks": []any{
				map[string]any{"ruleId": "R-ENG-7", "mode": "code",
					"checker": "lint/max-file-lines.sh", "severity": "error"},
			},
		}},
	}
}

// writeOversizeFile 落一个 801 行的受检文件（R-ENG-7 超限样本；801 行全为 `// x` 注释行）。
func writeOversizeFile(t *testing.T, target string) string {
	t.Helper()
	var b strings.Builder
	for i := 0; i < 801; i++ {
		b.WriteString("// x\n")
	}
	dir := filepath.Join(target, "pkg")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "oversize.go")
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestVerifyGateEng7BlocksOversizeRun 验收③端到端（#200）：真实 lint/max-file-lines.sh 命令模板——
// 超限文件 → verdict.OK=false + error findings（卡 Verify）；拆分删除后重审 → OK=true 放行
// （onFail=retry-develop 的出路由 workflow 声明面承担，本 gate 只负责 fail 判定词形）。
func TestVerifyGateEng7BlocksOversizeRun(t *testing.T) {
	root := t.TempDir()
	schemeDir := writeLintScripts(t, root, "max-file-lines.sh")
	target := filepath.Join(root, "target")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	// 真实桥（cmd/cored 既有伴生件——净入脚本词形→findings JSON 契约，逐行转 error findings）。
	src, err := os.ReadFile(filepath.Join("lint-json-bridge.sh"))
	if err != nil {
		t.Fatalf("桥脚本不可达: %v", err)
	}
	writeLintScript(t, root, "lint-json-bridge.sh", string(src))
	// max-file-lines.sh 主体（与 core_design/lint/max-file-lines.sh 同词形的受检扩展名单行；
	// 在册脚本带 bash 数组/进程替换，本测试仓用等价 awk 单行保持机械判据一致：>800 行=OVER）。
	body := `#!/usr/bin/env bash
cd "${1:-$(dirname "$0")/..}"
fail=0
while IFS= read -r f; do
  base="${f##*/}"; ext="${base##*.}"
  case "$ext" in go|ts|js|mjs|sh|py) ;; *) continue ;; esac
  lines="$(awk 'END{print NR}' "$f" 2>/dev/null)" || continue
  if [ "$lines" -gt 800 ]; then echo "OVER  $f  ${lines} 行（上限 800）"; fail=1; fi
done < <(git ls-files)
[ "$fail" -ne 0 ] && exit 1
exit 0
`
	writeLintScript(t, root, "max-file-lines.sh", body)

	vg := newEng7Gate(t, eng7Scheme(schemeDir), schemeDir, target)
	oversize := writeOversizeFile(t, target)
	// git ls-files 需要 git 仓上下文——被审目录 init 一个空仓（与部署侧仓内审核同构）。
	if out, err := exec.Command("git", "-C", target, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v (%s)", err, out)
	}
	if out, err := exec.Command("git", "-C", target, "add", "-A").CombinedOutput(); err != nil {
		t.Fatalf("git add: %v (%s)", err, out)
	}
	// ① 超限样本：fail 词形（OK=false + error findings≥1）→ run 卡 Verify。
	// 证据词形（文件名/行数）不进 verdict note（engine 词形只留计数）——由
	// TestVerifyGateEng7FindingsListOversizeFile 经 findings op auditId 回查专证。
	blocked := vg.Verify(workflow.RunRecord{Workflow: "dev-loop", Run: 1})
	if blocked.OK {
		t.Fatalf("改动文件 >800 行的修复 run 应被拦下（OK=false），实得: %+v", blocked)
	}
	if blocked.ErrorFindings < 1 {
		t.Fatalf("超限样本应产出 error findings（证据随 run 留痕）: %+v", blocked)
	}
	if !strings.Contains(blocked.Note, "卡 Verify") {
		t.Fatalf("fail 判定词形缺「卡 Verify」注记: %s", blocked.Note)
	}

	// ② 修复（超限文件拆分移除）→ 重审放行。
	if err := os.Remove(oversize); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", target, "add", "-A").CombinedOutput(); err != nil {
		t.Fatalf("git add: %v (%s)", err, out)
	}
	passed := vg.Verify(workflow.RunRecord{Workflow: "dev-loop", Run: 2})
	if !passed.OK {
		t.Fatalf("拆分后重审应放行（OK=true），实得: %+v（%s）", passed, passed.Note)
	}
}

// TestVerifyGateEng7FindingsListOversizeFile 直查 findings op 证据词形：超限文件名与行数进
// findings（「lint/max-file-lines.sh 既有，验收报告引用」的证据锚——auditId 可回查）。
func TestVerifyGateEng7FindingsListOversizeFile(t *testing.T) {
	root := t.TempDir()
	schemeDir := writeLintScripts(t, root, "max-file-lines.sh")
	target := filepath.Join(root, "target")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	// 真实桥 + 与在册 checker 等价的 awk 单行 max-file-lines.sh（机械判据一致：>800 行=OVER）。
	src, err := os.ReadFile(filepath.Join("lint-json-bridge.sh"))
	if err != nil {
		t.Fatalf("桥脚本不可达: %v", err)
	}
	writeLintScript(t, root, "lint-json-bridge.sh", string(src))
	body := `#!/usr/bin/env bash
cd "${1:-$(dirname "$0")/..}"
fail=0
while IFS= read -r f; do
  base="${f##*/}"; ext="${base##*.}"
  case "$ext" in go|ts|js|mjs|sh|py) ;; *) continue ;; esac
  lines="$(awk 'END{print NR}' "$f" 2>/dev/null)" || continue
  if [ "$lines" -gt 800 ]; then echo "OVER  $f  ${lines} 行（上限 800）"; fail=1; fi
done < <(git ls-files)
[ "$fail" -ne 0 ] && exit 1
exit 0
`
	writeLintScript(t, root, "max-file-lines.sh", body)
	vg := newEng7Gate(t, eng7Scheme(schemeDir), schemeDir, target)
	writeOversizeFile(t, target)
	if out, err := exec.Command("git", "-C", target, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v (%s)", err, out)
	}
	if out, err := exec.Command("git", "-C", target, "add", "-A").CombinedOutput(); err != nil {
		t.Fatalf("git add: %v (%s)", err, out)
	}
	blocked := vg.Verify(workflow.RunRecord{Workflow: "dev-loop", Run: 1})
	if blocked.OK {
		t.Fatalf("前置失准：超限样本应 fail 实得 %+v", blocked)
	}
	// 经 findings op 直取证据（auditId 回查面）——证据词形含文件名与行数。
	out, err := vg.conn.Invoke(t.Context(), codeaudit.OpFindings, []byte(fmt.Sprintf(`{"auditId":%q}`, blocked.AuditID)))
	if err != nil {
		t.Fatalf("findings 回查失败: %v", err)
	}
	var res codeaudit.Result
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("findings 不可解析: %v", err)
	}
	joined := ""
	for _, f := range res.Findings {
		joined += f.File + " | " + f.Message + "\n"
	}
	if !strings.Contains(joined, "oversize.go") {
		t.Fatalf("findings 未点名超限文件: %s", joined)
	}
	if !strings.Contains(joined, "801") {
		t.Fatalf("findings 未带行数证据: %s", joined)
	}
}
