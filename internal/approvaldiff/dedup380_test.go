// dedup380_test.go —— issue #380 锚测：同内容提案去重（内容指纹 + 源头减产 + 台账半边）。
// ① 指纹跨端同词形（与 web/src/core/fingerprint.js proposalFingerprintOf 互证向量）；
// ② 同名提案已挂起（submitted 在册/待批草稿）→ guardProposalDedup 机械收敛 defer；
// ③ 同名提案已 apply（ProposalAppliedLookup 台账）→ 收敛且理由固化台账词形；
// ④ 查询面缺席/异名/fix 项 → 零翻转（不误伤）。
package approvaldiff

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/proposal"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

// Test380FingerprintStable 内容指纹稳定词形（跨端互证向量——JS 侧同输入同值）。
func Test380FingerprintStable(t *testing.T) {
	got := Fingerprint("Proposal", "global", "bind-friddle-core_system_workservice-380",
		"apiVersion: core/v1\nkind: Proposal")
	if got != "0c9cf7a02cdf28e2" {
		t.Fatalf("指纹与 JS 侧互证向量不符: %s", got)
	}
	if Fingerprint("Proposal", "global", "x", "a") != Fingerprint("Proposal", "global", "x", "a") {
		t.Fatal("同输入指纹不同值")
	}
	if Fingerprint("Proposal", "global", "x", "a") == Fingerprint("Proposal", "global", "x", "b") {
		t.Fatal("不同正文指纹同值")
	}
	if Fingerprint("Proposal", "global", "x", "a") == Fingerprint("Proposal", "svc", "x", "a") {
		t.Fatal("scope/identity 未入键")
	}
}

// Test380GuardConvergesOnPendingDraft 同名提案已在审批面草稿（submitted 待批）→ defer 理由固化。
func Test380GuardConvergesOnPendingDraft(t *testing.T) {
	ctx := context.Background()
	ds := draft.NewStore(nil)
	repo := "core_system_workservice"
	propName := BindFriddleProposalName(repo, "380")
	content := RenderBindFriddleProposal(BindFriddleMeta{
		Name: propName, Status: proposal.StatusSubmitted,
		Repo: repo, Issue: "380", Involved: "Repository/global/" + repo + "#380",
	})
	if err := ds.Put(&draft.Draft{Kind: "Proposal", Scope: "global", Name: propName,
		Content: []byte(content), FieldManager: "judge:bind-friddle"}); err != nil {
		t.Fatalf("落草稿: %v", err)
	}
	r := &Runner{G: &Generator{Drafts: ds, Logf: func(string, ...any) {}}}
	items := []planItem{{Key: "380", Action: "defer", Reason: "judge: defer | 依据: 需人工裁决",
		Involved: "Repository/global/" + repo + "#380"}}
	if n := r.guardProposalDedup(ctx, items, ds, nil, nil, repo); n != 1 {
		t.Fatalf("同名待批草稿应收敛 1 项: n=%d", n)
	}
	if !strings.Contains(items[0].Reason, "同类提案滤重") || !strings.Contains(items[0].Reason, propName) {
		t.Fatalf("理由应固化滤重词形与提案名: %s", items[0].Reason)
	}
}

// Test380GuardConvergesOnLedger 同名提案已 apply（台账命中）→ 收敛且词形带「已 apply 台账」。
func Test380GuardConvergesOnLedger(t *testing.T) {
	ctx := context.Background()
	repo := "core_system_workservice"
	propName := BindFriddleProposalName(repo, "381")
	lookup := &fakeLedger380{m: map[string]string{propName: "rv=3 ok"}}
	r := &Runner{G: &Generator{Logf: func(string, ...any) {}}}
	items := []planItem{{Key: "381", Action: "defer", Reason: "judge: defer | 依据: x",
		Involved: "Repository/global/" + repo + "#381"}}
	if n := r.guardProposalDedup(ctx, items, nil, nil, lookup, repo); n != 1 {
		t.Fatalf("台账命中应收敛 1 项: n=%d", n)
	}
	if !strings.Contains(items[0].Reason, "已 apply 台账") || !strings.Contains(items[0].Reason, "rv=3") {
		t.Fatalf("理由应标台账半边与行摘要: %s", items[0].Reason)
	}
}

// Test380GuardConvergesOnSubmittedObject 同名提案已落库且 status=submitted（待批对象在册）→ 收敛。
func Test380GuardConvergesOnSubmittedObject(t *testing.T) {
	ctx := context.Background()
	repo := "core_system_workservice"
	propName := BindFriddleProposalName(repo, "382")
	content := RenderBindFriddleProposal(BindFriddleMeta{
		Name: propName, Status: proposal.StatusSubmitted,
		Repo: repo, Issue: "382", Involved: "Repository/global/" + repo + "#382",
	})
	repoStub := &bindRepoStub{objs: map[string]*repository.Object{}}
	repoStub.objs["Proposal/global/"+propName] = &repository.Object{
		Kind: "Proposal", Scope: "global", Name: propName, ResourceVersion: 2, Content: []byte(content)}
	r := &Runner{G: &Generator{Logf: func(string, ...any) {}}}
	items := []planItem{{Key: "382", Action: "defer", Reason: "judge: defer | 依据: x",
		Involved: "Repository/global/" + repo + "#382"}}
	if n := r.guardProposalDedup(ctx, items, nil, repoStub, nil, repo); n != 1 {
		t.Fatalf("在册待批对象应收敛 1 项: n=%d", n)
	}
}

// Test380GuardNoFalsePositive 查询面缺席/异名/fix 项 → 零翻转（不误伤）。
func Test380GuardNoFalsePositive(t *testing.T) {
	ctx := context.Background()
	ds := draft.NewStore(nil)
	repo := "core_system_workservice"
	// 在册的是别的内容（不同 issue——异名提案）不得误拦。
	other := RenderBindFriddleProposal(BindFriddleMeta{
		Name: BindFriddleProposalName(repo, "999"), Status: proposal.StatusSubmitted,
		Repo: repo, Issue: "999", Involved: "Repository/global/" + repo + "#999",
	})
	if err := ds.Put(&draft.Draft{Kind: "Proposal", Scope: "global",
		Name: BindFriddleProposalName(repo, "999"), Content: []byte(other),
		FieldManager: "judge:bind-friddle"}); err != nil {
		t.Fatalf("落草稿: %v", err)
	}
	r := &Runner{G: &Generator{Drafts: ds, Logf: func(string, ...any) {}}}
	items := []planItem{{Key: "383", Action: "defer", Reason: "judge: defer | 依据: x"}}
	if n := r.guardProposalDedup(ctx, items, ds, nil, nil, repo); n != 0 {
		t.Fatalf("异名提案不得误拦: n=%d", n)
	}
	fixItems := []planItem{{Key: "383", Action: "fix", Reason: "judge: fix"}}
	if n := r.guardProposalDedup(ctx, fixItems, ds, nil, nil, repo); n != 0 {
		t.Fatalf("fix 项不该被滤重改写: n=%d", n)
	}
	if n := r.guardProposalDedup(ctx, items, nil, nil, nil, repo); n != 0 {
		t.Fatalf("查询面缺席应诚实不拦: n=%d", n)
	}
}

// fakeLedger380 台账替身（最小 ProposalAppliedLookup 实现）。
type fakeLedger380 struct{ m map[string]string }

func (f *fakeLedger380) AppliedProposalNames(_ context.Context) (map[string]string, error) {
	return f.m, nil
}

// List #380 测试替身补面：guardProposalDedup 走 List("Proposal","") 枚举在册提案（Get 不够）。
func (s *bindRepoStub) List(_ context.Context, kind, scope string) ([]*repository.Object, error) {
	out := []*repository.Object{}
	for _, o := range s.objs {
		if o.Kind != kind {
			continue
		}
		if scope != "" && o.Scope != scope {
			continue
		}
		out = append(out, o)
	}
	return out, nil
}
