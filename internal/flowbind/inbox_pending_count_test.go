package flowbind

import "testing"

// issue #283：审批待办计数与审批屏同源——InboxPendingCount 对最终行集逐行归类
// （ApprovalNeeded∧Proposal∧DocReview），NeedsHuman/reports 不计。证据：2026-12-05 实测
// GET /v1/inbox approvals.pending=0 而 items 有 1 条 class=Proposal 待批（两面账）。
func TestInboxPendingCountSameSourceAsItems(t *testing.T) {
	rows := []InboxRow{
		{Class: inboxApprovalNeeded, Kind: "workflow", Name: "gh-issue-trigger"},
		{Class: inboxProposal, Kind: "Proposal", Name: "prop-45"},
		{Class: inboxDocReview, Kind: "Workflow", Name: "dev-delivery"},
		{Class: inboxNeedsHuman, Kind: "", Name: ""}, // 报告类不进待办计数
		{Class: "Event", Kind: "", Name: ""},         // 未登记类不计
	}
	if got, want := InboxPendingCount(rows), 3; got != want {
		t.Fatalf("InboxPendingCount=%d（期望 %d——三可决类同源计数）", got, want)
	}
	if got := InboxPendingCount(nil); got != 0 {
		t.Fatalf("空行集=%d（期望 0）", got)
	}
}
