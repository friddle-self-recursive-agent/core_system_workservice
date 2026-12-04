// approval_assignee_test.go —— 审批绑定主体解析（req-approval-bind-user-feishu）单测：
// 提案提出人 → Task 回落 → role holder；解析不出=空（不匿名冒充）。
package main

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

func assigneeRepoFixture() *w7OwnerFakeRepo {
	return &w7OwnerFakeRepo{objs: []*repository.Object{
		{Kind: "Proposal", Scope: "global", Name: "p1",
			Content: []byte("apiVersion: core/v1\nkind: Proposal\nspec:\n  title: t\n  proposer: console:friddle\n")},
		{Kind: "Proposal", Scope: "global", Name: "p2",
			Content: []byte("spec:\n  proposer: agent:apply-workflow\n")},
		{Kind: "User", Scope: "global", Name: "friddle",
			Content: []byte("spec:\n  display: friddle\n  roles: [role/global/admin]\n  feishuAccountId: ou_x\n")},
		{Kind: "User", Scope: "global", Name: "quiet",
			Content: []byte("spec:\n  display: quiet\n  roles: [role/global/admin]\n  feishuNotify: false\n")},
		{Kind: "User", Scope: "global", Name: "other",
			Content: []byte("spec:\n  display: other\n  roles: [role/global/viewer]\n")},
	}}
}

func TestApprovalAssigneeResolve(t *testing.T) {
	r := assigneeRepoFixture()
	resolve := approvalAssigneeResolver(r)

	if u, b := resolve("Proposal/global/p1"); u != "friddle" || b != flowbind.AssigneeBasisProposalProposer {
		t.Fatalf("proposal p1=%s/%s（期望 friddle/proposal-proposer）", u, b)
	}
	// 无字段兜底：Proposal p2 的 agent 主体词不是人名 → role holder（feishuNotify=false 跳过）。
	if u, b := resolve("Proposal/global/p2"); u != "friddle" || b != flowbind.AssigneeBasisRoleHolder {
		t.Fatalf("proposal p2 兜底=%s/%s（期望 friddle/role-holder）", u, b)
	}
	if u, b := resolve("Workflow/global/wf-a"); u != "friddle" || b != flowbind.AssigneeBasisRoleHolder {
		t.Fatalf("workflow 兜底=%s/%s（期望 friddle/role-holder）", u, b)
	}
	if u, b := resolve("garbage"); u != "" || b != flowbind.AssigneeBasisNone {
		t.Fatalf("畸形键=%s/%s（期望未绑定）", u, b)
	}
}

func TestDispatchAssigneePrefersProposer(t *testing.T) {
	r := assigneeRepoFixture()
	fn := dispatchAssignee(r)
	rec := flowbind.DispatchRecord{Kind: flowbind.DispatchKindProposal, Scope: "global",
		Proposal: "p9", Proposer: "console:friddle"}
	if u, b := fn(rec); u != "friddle" || b != flowbind.AssigneeBasisProposalProposer {
		t.Fatalf("派单 proposer 绑定=%s/%s", u, b)
	}
	rec2 := flowbind.DispatchRecord{Kind: flowbind.DispatchKindWorkflow, Scope: "global", Connector: "wf-a"}
	if u, b := fn(rec2); u != "friddle" || b != flowbind.AssigneeBasisRoleHolder {
		t.Fatalf("派单兜底绑定=%s/%s", u, b)
	}
}

func TestUserFromProposer(t *testing.T) {
	cases := map[string]string{
		"console:friddle":      "friddle",
		"agent:apply-workflow": "apply-workflow",
		"human:friddle":        "friddle",
		"friddle":              "friddle",
		"agent/systems/x/lead": "lead",
		"":                     "",
		"console:":             "",
	}
	for in, want := range cases {
		if got := userFromProposer(in); got != want {
			t.Fatalf("userFromProposer(%q)=%q（期望 %q）", in, got, want)
		}
	}
}

func TestSplitObjectKey(t *testing.T) {
	k, s, n, ok := splitObjectKey("Task/systems/foo/bar-1")
	if !ok || k != "Task" || s != "systems/foo" || n != "bar-1" {
		t.Fatalf("split=%q/%q/%q/%v", k, s, n, ok)
	}
	if _, _, _, ok := splitObjectKey("Task/global"); ok {
		t.Fatal("两段键不应解析成功")
	}
}
