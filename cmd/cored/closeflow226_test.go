package main

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// fixPathVerified 判据钉死（#226，2026-12-01 用户令「修完验证通过了 issue 主动关闭」）：
// 只有 fix 路径（进入过 Verifying 且最终到达 Feedback）才允许回评后补 issue-close；
// defer 路径（Planning --defer--> Feedback，无 Verifying）只回评不关——留 open 待裁。
func TestFixPathVerifiedGatesIssueClose(t *testing.T) {
	fix := workflow.RunRecord{History: []workflow.HistoryRow{
		{From: "Idle", To: "Planning", On: "entry:sub:plan-item"},
		{From: "Planning", To: "Executing", On: "advance"},
		{From: "Executing", To: "Verifying", On: "advance"},
		{From: "Verifying", To: "Feedback", On: "advance"},
	}}
	if !fixPathVerified(fix) {
		t.Fatal("fix 路径（Verifying→Feedback）应判真——验收已过才关 issue")
	}
	// 发版支线同样验收已过：Verifying→Deploying→Delivering→Feedback（不得漏关）。
	release := workflow.RunRecord{History: []workflow.HistoryRow{
		{From: "Idle", To: "Planning", On: "entry:sub:plan-item"},
		{From: "Planning", To: "Executing", On: "advance"},
		{From: "Executing", To: "Verifying", On: "advance"},
		{From: "Verifying", To: "Deploying", On: "release"},
		{From: "Deploying", To: "Delivering", On: "advance"},
		{From: "Delivering", To: "Feedback", On: "advance"},
	}}
	if !fixPathVerified(release) {
		t.Fatal("发版支线（Verifying→Deploying→Delivering→Feedback）应判真——验收已过同样关 issue")
	}
	deferPath := workflow.RunRecord{History: []workflow.HistoryRow{
		{From: "Idle", To: "Planning", On: "entry:sub:plan-item"},
		{From: "Planning", To: "Feedback", On: "defer"},
	}}
	if fixPathVerified(deferPath) {
		t.Fatal("defer 路径（Planning→Feedback）应判假——只回评不关，留 open")
	}
	// verify 失败回 Executing（retry-develop）再失败终态：未到达 Feedback=不关。
	retry := workflow.RunRecord{History: []workflow.HistoryRow{
		{From: "Verifying", To: "Executing", On: "retry-develop"},
		{From: "Executing", To: "Verifying", On: "advance"},
		{From: "Verifying", To: "Executing", On: "retry-develop"},
	}}
	if fixPathVerified(retry) {
		t.Fatal("验收未过（retry-develop）不得关 issue")
	}
}
