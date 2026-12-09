package tracebasis

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

// fakeRepo 规则文档对象读源（RuleDocRev 对象形态验收——sqlite/git 两后端同口面）。
type fakeRepo struct{ objs map[string]*repository.Object }

func (f *fakeRepo) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	o, ok := f.objs[kind+"/"+scope+"/"+name]
	if !ok {
		return nil, repository.ErrNotFound
	}
	return o, nil
}

func (f *fakeRepo) List(_ context.Context, _, _ string) ([]*repository.Object, error) {
	return nil, repository.ErrNotFound
}

func (f *fakeRepo) Write(_ context.Context, _ *repository.Object, _, _ string) (int64, string, error) {
	return 0, "", repository.ErrNotFound
}

func (f *fakeRepo) Watch(_ context.Context) (<-chan string, error) {
	ch := make(chan string)
	close(ch)
	return ch, nil
}

func (f *fakeRepo) Close() error { return nil }

func TestRuleDocKeyWordShape(t *testing.T) {
	if got := RuleDocKey("rule/rule_ux.md"); got != "rule-ux" {
		t.Fatalf("rule/rule_ux.md → rule-ux，得 %q", got)
	}
	if got := RuleDocKey("rule/rule_doc.md"); got != "rule-doc" {
		t.Fatalf("下划线词形归一：得 %q", got)
	}
	if got := RuleDocKey("concepts/workflow.md"); got != "" {
		t.Fatalf("非规则族=空（不编造对象键）：得 %q", got)
	}
	if got := RuleDocKey("  "); got != "" {
		t.Fatalf("空=空：得 %q", got)
	}
}

// stubGet-only 源满足 repository.Repository 最小读口（编译期接口对账——方法集缺一不可）。
var _ repository.Repository = (*fakeRepo)(nil)

func TestRuleDocRevFromRepo(t *testing.T) {
	repo := &fakeRepo{objs: map[string]*repository.Object{
		"Rule/global/rule-ux": {Kind: "Rule", Scope: "global", Name: "rule-ux", ResourceVersion: 42},
	}}
	if got := RuleDocRev(repo, ChecklistRef); got != "42" {
		t.Fatalf("检查单现 rv 应 42，得 %q", got)
	}
	if got := RuleDocRev(repo, "concepts/workflow.md"); got != "" {
		t.Fatalf("非规则族不查对象：得 %q", got)
	}
	if got := RuleDocRev(nil, ChecklistRef); got != "" {
		t.Fatalf("读源缺席=空（不冒充）：得 %q", got)
	}
	empty := &fakeRepo{objs: map[string]*repository.Object{}}
	if got := RuleDocRev(empty, ChecklistRef); got != "" {
		t.Fatalf("对象缺席=空：得 %q", got)
	}
}

func TestVerifyDocDeclaredWordShape(t *testing.T) {
	const issue = "Repository/global/core_system_workservice#197"
	d := VerifyDocDeclared(issue, "42")
	if len(d.Verifies) != 2 {
		t.Fatalf("verifies 应两条（原 issue + 检查单锚），得 %d：%+v", len(d.Verifies), d.Verifies)
	}
	if d.Verifies[0].Doc != issue {
		t.Fatalf("首条应声明原 issue，得 %+v", d.Verifies[0])
	}
	if d.Verifies[1].Doc != ChecklistRef || d.Verifies[1].Rev != "42" {
		t.Fatalf("检查单锚应带 ref@rv，得 %+v", d.Verifies[1])
	}
	if len(d.Verifies[1].Sections) != 4 || d.Verifies[1].Sections[0] != "R-UX-3" {
		t.Fatalf("sections 应逐条 R-UX 条款，得 %+v", d.Verifies[1].Sections)
	}
	if !strings.Contains(strings.Join(d.Verifies[1].Sections, ","), "R-UX-12") {
		t.Fatalf("R-UX-12 缺席：%+v", d.Verifies[1].Sections)
	}
	// rev 缺席=不写 designRev（不冒充 stale 判据）。
	d2 := VerifyDocDeclared(issue, "")
	if d2.Verifies[1].Rev != "" {
		t.Fatalf("rev 缺席不得写对齐 rv：%+v", d2.Verifies[1])
	}
	// 非 issue 词形=零声明（不伪造 trace）。
	if !VerifyDocDeclared("Workflow/global/verify-vlm-frontend", "7").Empty() {
		t.Fatal("非 issue 锚不得派生验收声明")
	}
	if !VerifyDocDeclared("", "").Empty() {
		t.Fatal("空锚=零声明")
	}
}

func TestBuiltinWorkflowDeclaredAnchors(t *testing.T) {
	for _, n := range BuiltinWorkflows() {
		d := BuiltinWorkflowDeclared(n)
		if d.Empty() || len(d.Verifies) != 1 {
			t.Fatalf("%s 设计锚声明缺席：%+v", n, d)
		}
		if d.Verifies[0].Doc != BuiltinDoc || d.Verifies[0].Rev != "69" {
			t.Fatalf("%s 锚词形错（应 concepts/workflow.md@69）：%+v", n, d.Verifies[0])
		}
		if len(d.Verifies[0].Sections) == 0 {
			t.Fatalf("%s 应带权威章节锚：%+v", n, d.Verifies[0])
		}
	}
	for _, n := range []string{"simple-shot", "watch-only", "custom-flow", ""} {
		if !BuiltinWorkflowDeclared(n).Empty() {
			t.Fatalf("不在册名 %q 不得编造设计关联", n)
		}
	}
}

func TestTraceDeclYAMLParsableByTraceIn(t *testing.T) {
	const issue = "Repository/global/core_system_workservice#189"
	d := VerifyDocDeclared(issue, "7")
	y := TraceDeclYAML(d)
	for _, token := range []string{"trace:", "verifies:", issue,
		"designRev: '7'", "rule/rule_ux.md", "R-UX-11"} {
		if !strings.Contains(y, token) {
			t.Errorf("trace YAML 缺 token %q：\n%s", token, y)
		}
	}
	front := "---\nname: acceptance-run1\n" + y + "---\n# 正文\n"
	root, container, _, ok := contextidx.SplitFrontForTest([]byte(front))
	if !ok {
		t.Fatalf("frontmatter 不可解析：%s", front)
	}
	got := contextidx.TraceInForTest(container, root)
	if len(got.Verifies) != 2 {
		t.Fatalf("contextidx.traceIn 应解析出 2 条 verifies，得 %+v", got.Verifies)
	}
	if got.Verifies[0].Doc != issue {
		t.Fatalf("解析回读 issue 锚不符：%+v", got.Verifies[0])
	}
	if got.Verifies[1].Rev != "7" {
		t.Fatalf("解析回读 designRev 不符：%+v", got.Verifies[1])
	}
	if len(got.Verifies[1].Sections) != 4 {
		t.Fatalf("解析回读 sections 不符：%+v", got.Verifies[1].Sections)
	}
	if got := TraceDeclYAML(Declared{}); got != "" {
		t.Fatalf("零声明=空串：%q", got)
	}
}

func TestVerifyDocKeyWordShape(t *testing.T) {
	scope, name := VerifyDocKey(5)
	if scope != "global" || name != "acceptance-run5" {
		t.Fatalf("验收报告键词形不符：%s/%s", scope, name)
	}
}
