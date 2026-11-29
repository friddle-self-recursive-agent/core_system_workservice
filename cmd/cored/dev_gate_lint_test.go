package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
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
// （examples/developer-system/system.yaml，#70/#72 三闸文本载体）。载体已从「flow-map
// 嵌块标量」修为块序列+块标量规范形态——本测试钉死「机读可达且三闸零缺口」，防止
// 回归到「文本在但运行时 ops=0」的假合规。兄弟仓缺席=跳过，不把环境差异冒充为声明漂移。
func TestLintDeveloperServiceDescRealDeclaration(t *testing.T) {
	real := filepath.Join("..", "..", "..", "core_system_instance", "examples", "developer-system", "system.yaml")
	if _, err := os.Stat(real); err != nil {
		t.Skipf("兄弟仓在册声明不在本工作区，跳过对账锚: %v", err)
	}
	if got := LintDeveloperServiceDescFile(real); len(got) != 0 {
		t.Fatalf("在册载体应机读可达且三闸零缺口，得到 %v", got)
	}
}

// gateRepo 最小 repository.Repository 桩：只供 serviceJobLookupWithGates 现读投影，
// 不模拟写入/事件（本测试面只读 ServiceDesc 文档内容）。
type gateRepo struct{ objects []*repository.Object }

func (r gateRepo) Get(context.Context, string, string, string) (*repository.Object, error) {
	return nil, nil
}
func (r gateRepo) List(context.Context, string, string) ([]*repository.Object, error) {
	return r.objects, nil
}
func (r gateRepo) Write(context.Context, *repository.Object, string, string) (int64, string, error) {
	return 0, "", nil
}
func (r gateRepo) Watch(context.Context) (<-chan string, error) { return nil, nil }
func (r gateRepo) Close() error                                 { return nil }

// TestServiceJobLookupWithGatesRealDeclaration #70/#72 运行时消费锚：在册 YAML
// 经 serviceJobLookupWithGates（与 lint 同源的逐文档投影）必须解析出 ops（>0），
// develop 作业三闸文本机读可达，且「未 push=不 converged」词形在场。漂移样本文本
// 仍可派发但缺口显式返回（写入即验不翻转运行行为）；非法载体 ok=false + parse 缺口
// （静默 ops=0 Regression 被钉死）。
func TestServiceJobLookupWithGatesRealDeclaration(t *testing.T) {
	real := filepath.Join("..", "..", "..", "core_system_instance", "examples", "developer-system", "system.yaml")
	raw, err := os.ReadFile(real)
	if err != nil {
		t.Skipf("兄弟仓在册声明不在本工作区，跳过对账锚: %v", err)
	}
	repo := gateRepo{objects: []*repository.Object{
		{Kind: "ServiceDesc", Name: "developer-system", Scope: "global", Content: raw},
	}}
	job, gaps, ok := serviceJobLookupWithGates(repo, "developer-system", "develop")
	if !ok || len(gaps) != 0 || strings.TrimSpace(job) == "" {
		t.Fatalf("在册 develop 作业应机读可达且零闸缺口（ok=%v gaps=%v job空=%v）", ok, gaps, strings.TrimSpace(job) == "")
	}
	for _, kw := range []string{
		"go build ./...", "git push origin agent/issue-<N>",
		"push 失败", "push 回执缺失时禁止 [decision:done]", "[decision:blocked]",
	} {
		if !strings.Contains(job, kw) {
			t.Fatalf("三闸文本机读可达缺锚 %q（job=%s）", kw, job)
		}
	}
	// spec.ops>0 的第二个证据：acceptance 作业同样可读（不是只读到 frontmatter）。
	if ajob, agaps, aok := serviceJobLookupWithGates(repo, "developer-system", "acceptance"); !aok || len(agaps) != 0 || !strings.Contains(ajob, "[decision:done]") {
		t.Fatalf("acceptance 作业应同样机读可达（ok=%v gaps=%v job=%s）", aok, agaps, ajob)
	}

	// 写入即验：build 闸文本漂移 → 作业照常返回（不翻转派发），缺口在出口显式暴露。
	drift := strings.ReplaceAll(string(raw),
		"4. build 验证：/usr/local/go/bin/go build ./... && /usr/local/go/bin/go vet ./...（有 *_test.go 再跑 go test ./...），全绿才算完成；不绿就修到绿，修不动如实报告阻塞点。",
		"4. 直接提交，不做任何检查。")
	if drift == string(raw) {
		t.Fatal("漂移样例替换未命中在册 job 文本（测试锚过期）")
	}
	driftRepo := gateRepo{objects: []*repository.Object{
		{Kind: "ServiceDesc", Name: "developer-system", Scope: "global", Content: []byte(drift)},
	}}
	_, dgaps, dok := serviceJobLookupWithGates(driftRepo, "developer-system", "develop")
	if !dok || len(dgaps) != 1 || !strings.Contains(dgaps[0], "build-gate") {
		t.Fatalf("build 闸漂移应在读取出口报单缺口 build-gate（ok=%v gaps=%v）", dok, dgaps)
	}

	// 历史非法载体（flow-map 嵌块标量）：解析失败=ok=false + parse 缺口，不静默 ops=0。
	bad := "---\nname: developer-system\n---\nspec:\n  ops:\n    - {op: develop, job: |-\n        随便写点\n      }\n"
	badRepo := gateRepo{objects: []*repository.Object{
		{Kind: "ServiceDesc", Name: "developer-system", Scope: "global", Content: []byte(bad)},
	}}
	bjob, bgaps, bok := serviceJobLookupWithGates(badRepo, "developer-system", "develop")
	if bok || bjob != "" || len(bgaps) != 1 || !strings.Contains(bgaps[0], "service-desc-parse") {
		t.Fatalf("非法载体应 ok=false + 显式解析缺口（ok=%v job=%q gaps=%v）", bok, bjob, bgaps)
	}
}
