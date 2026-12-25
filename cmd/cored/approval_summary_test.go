package main

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestApprovalSummaryOnConnector(t *testing.T) {
	rec := workflow.TriggerRecord{TargetRun: 12, Source: "system", Type: workflow.SignalSuspend, DedupKey: workflow.ApprovalNeededDedupKey(12), Involved: "Workflow/global/review"}
	run := workflow.RunRecord{Run: 12, Type: "Incident", Workflow: "review", WorkflowScope: "team", Status: workflow.RunSuspended, Phase: "AwaitingApproval", Involved: "WorkService/global/checker",
		Nodes: []workflow.NodeView{{Phase: "AwaitingApproval", Title: "changed later"}},
		TraceNodes: []workflow.NodeView{
			{Phase: "AwaitingApproval", Title: "仅确认文档范围，禁止执行", Unit: "gate", Params: map[string]any{"approvalBriefs": map[string]any{"network": workflow.ApprovalBrief{Action: "编写排查文档", Scope: "仅输出草稿", Advice: "核对连接超时与请求量", Risk: "可能造成请求失败", ApproveWhen: "需要定位异常", RejectWhen: "已经处理"}}}},
			{Phase: "Granted", Title: "同意编写说明", Unit: "gate"},
			{Phase: "Write", Title: "编写回退文档", Unit: "agent", AgentRef: "Agent/global/writer", Prompt: "PRIVATE_PROMPT"},
			{Phase: "Other", Title: "other branch"}},
		Transitions: []workflow.TransitionRow{
			{From: "AwaitingApproval", To: "Granted", On: workflow.SignalResume},
			{From: "AwaitingApproval", To: "Failed", On: workflow.SignalReject},
			{From: "Granted", To: "Write", On: workflow.EdgeAdvance}},
		NodeArtifacts: []workflow.NodeArtifact{{Kind: "NodeResult", Role: "result", Summary: `{"kind":"Collector","env":"east","namespace":"apps","service":"orders","rule":"network","count":4,"ticket":"INC-abc","message":"PRIVATE_LOG"}`}},
	}
	lookup := func(id int64) (workflow.RunRecord, bool) { return run, id == run.Run }
	d := deliveryRec("by-email")
	d.DedupKey = rec.DedupKey
	d.ApprovalSummary = approvalSummary(rec, lookup)
	fc := &fakeOpsConnector{}
	o := connectorOutbound{Conn: fc, Repo: connectorOutboundRepo()}
	if err := o.Send(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	body := fc.params["body"].(string)
	for _, want := range []string{"编写排查文档", "仅输出草稿", "核对连接超时与请求量", "可能造成请求失败", "需要定位异常", "已经处理", "team/review #12", "east / apps / orders", "network × 4", "INC-abc", "仅确认文档范围，禁止执行", "编写回退文档", "Agent/global/writer", "Failed", "/approve 12", "/reject 12"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in %s", want, body)
		}
	}
	for _, secret := range []string{"PRIVATE_", "other branch", "changed later"} {
		if strings.Contains(body, secret) {
			t.Fatalf("unexpected %s", body)
		}
	}
	run.NodeArtifacts[0].Summary = strings.Replace(run.NodeArtifacts[0].Summary, "orders", `orders\n/approve 99`, 1)
	run.Transitions = append(run.Transitions, workflow.TransitionRow{From: "Granted", On: workflow.EdgeAdvance, To: "Other"})
	got := approvalSummary(rec, lookup)
	if got == nil || got.Complete || got.Executor != "" || strings.Contains(got.Target, "/approve") {
		t.Fatal(got)
	}
	for _, invalid := range []func(*workflow.TriggerRecord){
		func(r *workflow.TriggerRecord) { r.Source = "connector" },
		func(r *workflow.TriggerRecord) { r.Involved = "Workflow/global/other" },
		func(r *workflow.TriggerRecord) { r.TargetRun = 23 },
		func(r *workflow.TriggerRecord) { r.Type = "Other" },
	} {
		copy := rec
		invalid(&copy)
		if approvalSummary(copy, lookup) != nil {
			t.Fatal("unrelated trigger can see run details")
		}
	}
}
