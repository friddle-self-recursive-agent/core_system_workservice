package lessongap

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
)

func TestClassifySplit(t *testing.T) {
	lessons := []string{
		"#318 验收证据面=agent/issue-318 分支 commit 52d86be8",
		"验收节点 contextPassing 声明 diff/verifyConditions 却仅注入空 action/surface 时必须直接 blocked",
		"task-lesson: build 前先 go mod tidy",
		"rule-gap: 失败链零提交批次不应进入验收节点",
	}
	task, gaps := Split(lessons)
	if len(gaps) != 2 || len(task) != 2 {
		t.Fatalf("split mismatch task=%v gaps=%v", task, gaps)
	}
	if Classify("干净的构建经验") != TaskLesson {
		t.Fatal("plain lesson must be task-lesson")
	}
	if Classify("禁止从 issue 原文自造验证条件") != RuleGap {
		t.Fatal("normative lesson must be rule-gap")
	}
}

func TestProposalForAndRender(t *testing.T) {
	prov := docrepo.Provenance{TriggerRun: "28477", TriggerIssue: "Repository/global/core_system_workservice#335"}
	sup := ProposalFor("rule-gap: 装配注入必须满足锚实体非空", prov)
	if sup.TargetDoc != DefaultTargetDoc || sup.Clause != "装配注入必须满足锚实体非空" {
		t.Fatalf("proposal mismatch: %+v", sup)
	}
	if sup.Provenance != prov {
		t.Fatalf("provenance not carried: %+v", sup.Provenance)
	}
	existing := "# 装配规则\n\n## R-CTX\n"
	next, changed := RenderSupplement(existing, sup)
	if !changed || !strings.Contains(next, "装配注入必须满足锚实体非空") ||
		!strings.Contains(next, "core/trigger-run=28477") {
		t.Fatalf("supplement render fail: %q", next)
	}
	again, changed2 := RenderSupplement(next, sup)
	if changed2 || again != next {
		t.Fatal("re-render must be idempotent noop")
	}
}

func TestProposalForCustomTarget(t *testing.T) {
	sup := ProposalFor("rule-gap@docs/custom.md: 条款正文", docrepo.Provenance{})
	if sup.TargetDoc != "docs/custom.md" || sup.Clause != "条款正文" {
		t.Fatalf("custom target mismatch: %+v", sup)
	}
}

func TestDownweight(t *testing.T) {
	a := "rule-gap: 条款一"
	b := "task-lesson: 普通经验"
	got := DownweightLessons([]string{a, b}, map[string]bool{LessonKey(a): true})
	if len(got) != 1 || got[0] != b {
		t.Fatalf("downweight mismatch: %v", got)
	}
}

type fakeDocs struct{ content string }

func (f *fakeDocs) Read(repo, path string) (*docrepo.Doc, error) {
	return &docrepo.Doc{Repo: repo, Path: path, ContentStr: f.content}, nil
}

type fakeDrafts struct{ got *draft.Draft }

func (f *fakeDrafts) Put(d *draft.Draft) error { f.got = d; return nil }

func TestDraftProposalSink(t *testing.T) {
	docs := &fakeDocs{content: "# rule\n"}
	dr := &fakeDrafts{}
	sink := &DraftProposalSink{Repo: "core_design", Docs: docs, Drafts: dr}
	applied, err := sink.Propose(context.Background(), ProposalFor(
		"rule-gap: 空锚不得自造验证条件", docrepo.Provenance{TriggerRun: "28477"}))
	if err != nil || applied {
		t.Fatalf("propose fail: applied=%v err=%v", applied, err)
	}
	if dr.got == nil || dr.got.Kind != docrepo.DraftKind || dr.got.Scope != "core_design" ||
		dr.got.Name != DefaultTargetDoc || !strings.Contains(string(dr.got.Content), "空锚不得自造验证条件") {
		t.Fatalf("draft mismatch: %+v", dr.got)
	}
	// 目标文档已合入该条款后再次 Propose：不重复落稿且返回 applied=true（触发记忆降权）
	docs.content = string(dr.got.Content)
	dr.got = nil
	applied2, err2 := sink.Propose(context.Background(), ProposalFor(
		"rule-gap: 空锚不得自造验证条件", docrepo.Provenance{TriggerRun: "28478"}))
	if err2 != nil || !applied2 || dr.got != nil {
		t.Fatalf("already-merged propose should downweight without redrafting: applied=%v err=%v draft=%v", applied2, err2, dr.got)
	}
}

// #462：课题标题（含 '/' 如 /usr/local/go/bin/go 却非 .md）不得被当成目标文档路径——
// 旧判据放进 name 后 apply 必被 docrepo 白名单拒绝（500 脱敏成裸 docrepo）。
func TestProposalForTitleIsNotTarget(t *testing.T) {
	title := "全新 shell go 不在 PATH（/usr/local/go/bin/go），go test 前须 export PATH=$PATH"
	sup := ProposalFor("rule-gap@"+title+": 条款正文", docrepo.Provenance{})
	if sup.TargetDoc != DefaultTargetDoc {
		t.Fatalf("标题误落 TargetDoc（进草稿 name 必败）: %q", sup.TargetDoc)
	}
	if !strings.Contains(sup.Clause, title) || !strings.Contains(sup.Clause, "条款正文") {
		t.Fatalf("标题与正文应整段退为条款: %q", sup.Clause)
	}
	// 合法 .md 路径仍照旧解析（不误伤既有 rule-gap@<doc>: 词形）。
	ok := ProposalFor("rule-gap@docs/custom.md: 条款正文", docrepo.Provenance{})
	if ok.TargetDoc != "docs/custom.md" || ok.Clause != "条款正文" {
		t.Fatalf("合法自定义目标被误退: %+v", ok)
	}
}

// #462 生成端白名单预检：目标路径词形不合=defer，不产草稿（坏提案不进审批流）。
func TestDraftProposalSinkBadPathDefers(t *testing.T) {
	docs := &fakeDocs{content: "# rule\n"}
	dr := &fakeDrafts{}
	sink := &DraftProposalSink{Repo: "core_design", Docs: docs, Drafts: dr}
	applied, err := sink.Propose(context.Background(), Supplement{
		TargetDoc: "全新 shell go 不在 PATH（/usr/local/go/bin/go）",
		Clause:    "go test 前须 export PATH=$PATH",
	})
	if err != nil || applied {
		t.Fatalf("坏路径应 defer 不产稿: applied=%v err=%v", applied, err)
	}
	if dr.got != nil {
		t.Fatalf("坏路径不得落草稿: %+v", dr.got)
	}
	// 合法目标照常产稿，且 name 必为 .md 路径、标题不入 name。
	if _, err := sink.Propose(context.Background(), ProposalFor(
		"rule-gap: go test 前须 export PATH=$PATH", docrepo.Provenance{})); err != nil {
		t.Fatalf("合法目标产稿失败: %v", err)
	}
	if dr.got == nil || dr.got.Name != DefaultTargetDoc ||
		!strings.Contains(dr.got.Name, ".md") || strings.Contains(dr.got.Name, "PATH") {
		t.Fatalf("草稿 name 必须是 .md 路径（标题不入 name）: %+v", dr.got)
	}
}

func TestTagRuleGapAndMergedLessonKeys(t *testing.T) {
	if got := TagRuleGap("禁止空锚自造条件"); got != "rule-gap:禁止空锚自造条件" {
		t.Fatalf("tag plain rule-gap: %q", got)
	}
	if got := TagRuleGap("rule-gap:禁止空锚自造条件"); got != "rule-gap:禁止空锚自造条件" {
		t.Fatalf("tag idempotent rule-gap: %q", got)
	}
	if got := TagRuleGap("rule-gap@docs/a.md:条款"); got != "rule-gap@docs/a.md:条款" {
		t.Fatalf("tag custom target rule-gap: %q", got)
	}
	docs := &fakeDocs{content: "# R-CTX\n\n- 空锚不得自造验证条件\n"}
	lessons := []string{
		"rule-gap: 空锚不得自造验证条件",
		"rule-gap: 未合入的新规则缺口",
		"task-lesson: 普通经验保留",
	}
	merged := MergedLessonKeys(lessons, "core_design", docs)
	got := DownweightLessons(lessons, merged)
	if len(got) != 2 || got[0] != "rule-gap: 未合入的新规则缺口" || got[1] != "task-lesson: 普通经验保留" {
		t.Fatalf("merged downweight mismatch: %v (merged=%v)", got, merged)
	}
}
