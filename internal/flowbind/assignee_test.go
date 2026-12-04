// assignee_test.go —— 审批落到具体用户（req-approval-bind-user-feishu）单测：
// 派单批准投影随行 Assignee/AssigneeBasis/Channel；无解析面=未绑定（不匿名冒充）。
package flowbind

import (
	"testing"
	"time"
)

func TestApprovalAttachAssignee(t *testing.T) {
	log := NewApprovalLog(nil)
	s := &SyncApprovals{
		Log:     log,
		Channel: "im/feishu",
		Assignee: func(rec DispatchRecord) (string, string) {
			if rec.Proposal == "p1" {
				return "friddle", AssigneeBasisProposalProposer
			}
			return "", AssigneeBasisNone
		},
	}
	d := NewDispatchLog(nil)
	d.Approvals = s
	d.Dispatch(DispatchRecord{Kind: DispatchKindProposal, Proposal: "p1", Scope: "global",
		AutoLevel: "ask", At: time.Now()})
	d.Dispatch(DispatchRecord{Kind: DispatchKindWorkflow, Workflow: "wf-a", Scope: "global",
		Connector: "wf-a", AutoLevel: "ask", At: time.Now()})

	st := log.State()
	if len(st.Records) != 2 {
		t.Fatalf("批准投影行数=%d（期望 2）", len(st.Records))
	}
	if got := st.Records[0]; got.Assignee != "friddle" || got.AssigneeBasis != AssigneeBasisProposalProposer || got.Channel != "im/feishu" {
		t.Fatalf("proposal 审批绑定=%+v（期望 friddle/proposal-proposer/im/feishu）", got)
	}
	if got := st.Records[1]; got.Assignee != "" || got.AssigneeBasis != AssigneeBasisNone || got.Channel != "im/feishu" {
		t.Fatalf("无解析结果=未绑定（不匿名冒充），got=%+v", got)
	}
}

func TestApprovalBindingGeneric(t *testing.T) {
	s := &SyncApprovals{
		Log:     NewApprovalLog(nil),
		Channel: "im/feishu",
		Resolve: func(involved string) (string, string) {
			if involved == "Proposal/global/p1" {
				return "friddle", AssigneeBasisProposalProposer
			}
			return "", ""
		},
	}
	user, basis, ch := s.ApprovalBinding("Proposal/global/p1")
	if user != "friddle" || basis != AssigneeBasisProposalProposer || ch != "im/feishu" {
		t.Fatalf("ApprovalBinding(%q)=%s/%s/%s", "Proposal/global/p1", user, basis, ch)
	}
	user, basis, ch = s.ApprovalBinding("Workflow/global/wf-a")
	if user != "" || basis != AssigneeBasisNone || ch != "im/feishu" {
		t.Fatalf("无解析依据=未绑定，got=%s/%s/%s", user, basis, ch)
	}
}
