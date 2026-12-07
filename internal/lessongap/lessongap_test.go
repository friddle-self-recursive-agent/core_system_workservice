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
}
