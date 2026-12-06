// briefing291_test.go —— #291 根因②回归：briefing.issue 注入对 Proposal/Workflow 词形锚
// 的对象 spec 内联（involvedRepoIssue 只认 `<repo>#<int>`——Proposal/Workflow 锚此前恒缺席，
// 会话诚实 blocked 空转）。取不到对象/spec 全空=诚实缺席留空不编造（#174 同语义）。
package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// fakeSpec291Repo 对象读面假体（只实现 Get——objectSpecBrief 唯一依赖）。
type fakeSpec291Repo struct {
	objs map[string]*repository.Object
}

func (f *fakeSpec291Repo) Get(ctx context.Context, kind, scope, name string) (*repository.Object, error) {
	if o, ok := f.objs[kind+"/"+scope+"/"+name]; ok {
		return o, nil
	}
	return nil, errors.New("不在册")
}

func (f *fakeSpec291Repo) Close() error { return nil }

func (f *fakeSpec291Repo) List(ctx context.Context, kind, scope string) ([]*repository.Object, error) {
	return nil, errors.New("不在册")
}

func (f *fakeSpec291Repo) Write(ctx context.Context, o *repository.Object, fm, reason string) (int64, string, error) {
	return 0, "", errors.New("只读假体")
}

func (f *fakeSpec291Repo) Watch(ctx context.Context) (<-chan string, error) {
	return nil, errors.New("不在册")
}

// TestBriefingIssueProposalAnchor Proposal 词形 planItem 锚 → 对象 spec 内联进 brief.issue。
func TestBriefingIssueProposalAnchor(t *testing.T) {
	b := &serviceSpawnBridge{
		repo: &fakeSpec291Repo{objs: map[string]*repository.Object{
			"Proposal/global/audit-fix": {Kind: "Proposal", Name: "audit-fix", Content: []byte(
				"apiVersion: core/v1\nkind: Proposal\nspec:\n  title: 修审批漏推\n  goal: 审批后自动回评\n  acceptance: 回评在册\n")},
		}},
		memo: workflow.NewRunMemo(),
	}
	b.memo.Set(21, "planItem", map[string]any{"involved": "Proposal/global/audit-fix", "key": "k1"})
	brief := b.briefing(workflow.RunRecord{Run: 21, Involved: "Workflow/global/ref-chain"})
	issue, ok := brief["issue"].(string)
	if !ok || issue == "" {
		t.Fatal("Proposal 锚 briefing.issue 应内联对象 spec，实际缺席")
	}
	for _, word := range []string{"Proposal/audit-fix", "修审批漏推", "审批后自动回评", "acceptance: 回评在册"} {
		if !strings.Contains(issue, word) {
			t.Fatalf("issue 缺 %q: %q", word, issue)
		}
	}
}

// TestBriefingIssueObjectMissing 对象缺席=诚实缺席（brief 无 issue 键，不编造）。
func TestBriefingIssueObjectMissing(t *testing.T) {
	b := &serviceSpawnBridge{
		repo: &fakeSpec291Repo{objs: map[string]*repository.Object{}},
		memo: workflow.NewRunMemo(),
	}
	b.memo.Set(22, "planItem", map[string]any{"involved": "Workflow/global/ghost"})
	brief := b.briefing(workflow.RunRecord{Run: 22})
	if _, ok := brief["issue"]; ok {
		t.Fatalf("对象缺席不应编造 issue 原文: %#v", brief["issue"])
	}
}

// TestObjectSpecBriefWordForms 词形门：非 Proposal/Workflow 词形不读不冒充；spec 全空=空串。
func TestObjectSpecBriefWordForms(t *testing.T) {
	f := &fakeSpec291Repo{objs: map[string]*repository.Object{
		"Repository/global/foo": {Kind: "Repository", Name: "foo", Content: []byte("spec:\n  title: t\n")},
		"Proposal/global/empty": {Kind: "Proposal", Name: "empty", Content: []byte("spec:\n  proposer: console:friddle\n")},
	}}
	if out := objectSpecBrief(f, "Repository/global/foo"); out != "" {
		t.Fatalf("Repository 词形不冒充 issue 原文: %q", out)
	}
	if out := objectSpecBrief(f, "Proposal/global/empty"); out != "" {
		t.Fatalf("spec 字段全空=诚实缺席: %q", out)
	}
	if out := objectSpecBrief(f, "not-an-object-key"); out != "" {
		t.Fatalf("非法键词形=空: %q", out)
	}
	if out := objectSpecBrief(nil, "Proposal/global/x"); out != "" {
		t.Fatalf("repo 缺席=空: %q", out)
	}
}
