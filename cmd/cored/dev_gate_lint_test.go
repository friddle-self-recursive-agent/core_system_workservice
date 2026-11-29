package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// devJobFull #70/#72 三闸齐备的 develop 作业文本（词形取自 I/examples/developer-system/
// system.yaml spec.ops[develop].job 实物——lint 必须对在册声明零缺口）。
const devJobFull = `开发作业：
1. git worktree add worktrees/issue-<N> -b agent/issue-<N>。
2. build 验证：/usr/local/go/bin/go build ./... && /usr/local/go/bin/go vet ./...（有 *_test.go 再跑 go test ./...），全绿才算完成。
3. git add -A && git commit（message 首行=fix: <issue 标题> #<N>）；立即 git push origin agent/issue-<N>。
4. 输出执行结论（做了什么/push 回执/验证证据/阻塞点），并带 [decision:done] 标记（阻塞=[decision:blocked]）——push 回执缺失禁止 done。`

func TestLintDeveloperJobFullDeclarationZeroGaps(t *testing.T) {
	if got := LintDeveloperJob("developer-system", "develop", devJobFull); len(got) != 0 {
		t.Fatalf("在册三闸齐备作业应零缺口，得到 %v", got)
	}
}

func TestLintDeveloperJobGateByGate(t *testing.T) {
	cases := []struct {
		name, job, wantID string
	}{
		{"缺 build 闸", strings.ReplaceAll(devJobFull, "build 验证：/usr/local/go/bin/go build ./... && /usr/local/go/bin/go vet ./...（有 *_test.go 再跑 go test ./...），全绿才算完成。", "跳过验证环节，直接提交。"), "build-gate"},
		{"缺 push 闸", devJobWithoutPush(), "push-gate"},
		{"缺交付闸词形", strings.ReplaceAll(strings.ReplaceAll(devJobFull, "[decision:done]", "完成标记"), "[decision:blocked]", "阻塞标记"), "delivery-gate"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gaps := LintDeveloperJob("developer-system", "develop", tc.job)
			if len(gaps) != 1 || !strings.Contains(gaps[0], tc.wantID) {
				t.Fatalf("欲单缺口 %s，得到 %v", tc.wantID, gaps)
			}
		})
	}
}

// devJobWithoutPush 抹掉全部 push 族词形（含两处「push 回执」）的漂移样例。
func devJobWithoutPush() string {
	s := strings.ReplaceAll(devJobFull, "git push", "git 推送")
	s = strings.ReplaceAll(s, "push 回执", "分支回执")
	return strings.ReplaceAll(s, "回执缺失", "回执不全")
}

func TestLintDeveloperJobScopeAndAcceptance(t *testing.T) {
	if got := LintDeveloperJob("deploy-system", "develop", "随便什么"); got != nil {
		t.Fatalf("非 developer 系应不适用（nil），得到 %v", got)
	}
	if got := LintDeveloperJob("developer-system", "develop", "  "); got != nil {
		t.Fatalf("空作业应不适用（nil），得到 %v", got)
	}
	if got := LintDeveloperJob("developer-system", "acceptance", "全部通过输出 [decision:done]"); len(got) != 0 {
		t.Fatalf("验收作业只需交付闸词形，得到 %v", got)
	}
	if got := LintDeveloperJob("developer-system", "acceptance", "全部通过就算完成"); len(got) != 1 || !strings.Contains(got[0], "delivery-gate") {
		t.Fatalf("验收作业缺词形应单缺口 delivery-gate，得到 %v", got)
	}
	// builtin ServiceDesc 同名族同账（D/systems/builtin/developer-system）。
	builtin := LintDeveloperJob("builtin-developer-system", "develop", devJobFull)
	if len(builtin) != 0 {
		t.Fatalf("builtin 同名族应同账零缺口，得到 %v", builtin)
	}
}

func TestGateHitRequiresAllFamilies(t *testing.T) {
	fams := [][]string{{"alpha", "beta"}, {"gamma"}}
	if !gateHit("ALPHA and gamma", fams) {
		t.Fatal("族内任一命中+全部族命中应判在场（大小写不敏感）")
	}
	if gateHit("alpha only", fams) {
		t.Fatal("只命中一族不得判在场（AND across families）")
	}
	if gateHit("anything", nil) {
		t.Fatal("空词料族不得判在场")
	}
}

// devDescFullYAML 用块标量拼装在册 ServiceDesc（多行 job 不能塞进 flow-map 双引号串——
// YAML 会折叠换行，测的就不是真作业文本）。
func devDescFullYAML() string {
	job := strings.ReplaceAll(devJobFull, "\n", "\n        ")
	return `---
name: developer-system
docType: ServiceDesc
scope: global
---
spec:
  ops:
    - op: develop
      job: |-
        ` + job + `
    - op: acceptance
      job: |-
        验收作业：全部通过输出 [decision:done]，任一不通过 [decision:blocked]。
`
}

func TestLintDeveloperServiceDesc(t *testing.T) {
	if got := LintDeveloperServiceDesc([]byte(devDescFullYAML())); len(got) != 0 {
		t.Fatalf("在册 ServiceDesc 声明应零缺口，得到 %v", got)
	}
	drift := strings.ReplaceAll(strings.ReplaceAll(devDescFullYAML(),
		"build 验证：/usr/local/go/bin/go build ./... && /usr/local/go/bin/go vet ./...（有 *_test.go 再跑 go test ./...），全绿才算完成。", "跳过验证环节，直接提交。"),
		"[decision:done]，任一不通过 [decision:blocked]。", "逐条核对。")
	got := LintDeveloperServiceDesc([]byte(drift))
	if len(got) != 2 || !strings.Contains(strings.Join(got, "|"), "op=develop") || !strings.Contains(strings.Join(got, "|"), "op=acceptance") {
		t.Fatalf("双 op 漂移应各报一处（develop build + acceptance 词形），得到 %v", got)
	}
	if got := LintDeveloperServiceDesc([]byte("name: deploy-system\nspec: {}\n")); got != nil {
		t.Fatalf("非 developer 系文档应不适用（nil），得到 %v", got)
	}
	if got := LintDeveloperServiceDesc([]byte("::not yaml::\n\t:")); len(got) != 1 || !strings.Contains(got[0], "service-desc-parse") {
		t.Fatalf("不可解析文档应显式报缺口（不冒充合规），得到 %v", got)
	}
	if got := LintDeveloperServiceDesc([]byte("name: builtin-developer-system\nspec: {}\n")); got != nil {
		t.Fatalf("builtin 零 ops 形态合法（无作业即无闸可验），得到 %v", got)
	}
}

func TestLintDeveloperServiceDescFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "system.yaml")
	if err := os.WriteFile(p, []byte(devDescFullYAML()), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LintDeveloperServiceDescFile(p); len(got) != 0 {
		t.Fatalf("文件路径入口对在册声明应零缺口，得到 %v", got)
	}
	if got := LintDeveloperServiceDescFile(p + ".missing"); len(got) != 1 || !strings.Contains(got[0], "service-desc-read") {
		t.Fatalf("读取失败应显式报缺口，得到 %v", got)
	}
}

// TestLintDeveloperServiceDescRealDeclaration 对账锚：直接 lint I 仓在册声明实物
// （examples/developer-system/system.yaml，#70/#72 三闸文本载体）。在册文件把
// `job: |-` 写进 flow-map，yaml.v3 Decoder 判非法 → 本 lint 既报「载体不可机读」
// 又用行扫描核对三闸文本确实在场（文本在场≠运行时可读，二者不可混账）。
// 兄弟仓缺席=跳过，不把环境差异冒充为声明漂移。
func TestLintDeveloperServiceDescRealDeclaration(t *testing.T) {
	real := filepath.Join("..", "..", "..", "core_system_instance", "examples", "developer-system", "system.yaml")
	if _, err := os.Stat(real); err != nil {
		t.Skipf("兄弟仓在册声明不在本工作区，跳过对账锚: %v", err)
	}
	got := LintDeveloperServiceDescFile(real)
	if len(got) == 0 || !strings.Contains(got[0], "service-desc-parse") {
		t.Fatalf("在册载体 YAML 非法应显式报解析缺口（fail-closed），得到 %v", got)
	}
	for _, gap := range got[1:] {
		t.Fatalf("三闸文本应在册在场（gap 应仅载体不可机读一条，额外=%s），得到 %v", gap, got)
	}
}
