// routes_workflow_plan_test.go —— issue #52 验收：run 视图 plan session 可见面。
// plan-design 节点的 run 投影 planSession{sessionId, outputs, artifacts} 供前端下钻对话过程与
// PlanDoc/ImplDoc 原文；无 plan 节点的 run=nil 缺席，不编造。
package apiserver

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestPlanSessionPayloadVisible(t *testing.T) {
	r := workflow.RunRecord{
		Run: 52, Workflow: "core-system-developer-loop", Phase: "Executing", Status: workflow.RunRunning,
		SessionID: "dsh-plan-52",
		Nodes: []workflow.NodeView{
			{Name: "plan-design", Phase: "Planning", Unit: "agent", Op: "plan-design", Executor: "dsh",
				Outputs: []string{"PlanDoc", "ImplDoc"}},
		},
		History: []workflow.HistoryRow{
			{From: "Idle", To: "Planning", On: "entry:DocApplied"},
			{From: "Planning", To: "Planning", On: workflow.EdgePlanSpawn},
			{From: "Planning", To: "Planning", On: workflow.EdgePlanResume, SessionID: "dsh-plan-52"},
		},
		PlanArtifacts: []workflow.PlanArtifact{
			{DocType: "PlanDoc", Name: "PlanDoc-core_system_workservice-52"},
			{DocType: "ImplDoc", Name: "ImplDoc-core_system_workservice", URL: "docs/global/ImplDoc-core_system_workservice"},
		},
	}
	p := planSessionPayload(r)
	if p == nil {
		t.Fatal("plan-design run 应投影 planSession 面")
	}
	if p["sessionId"] != "dsh-plan-52" || p["node"] != "plan-design" {
		t.Fatalf("会话锚/节点投影不符: %+v", p)
	}
	outs, ok := p["outputs"].([]string)
	if !ok || len(outs) != 2 || outs[0] != "PlanDoc" || outs[1] != "ImplDoc" {
		t.Fatalf("声明产物投影不符: %+v", p["outputs"])
	}
	arts, ok := p["artifacts"].([]map[string]any)
	if !ok || len(arts) != 2 || arts[0]["docType"] != "PlanDoc" || arts[1]["url"] == nil {
		t.Fatalf("产物原文深链投影不符: %+v", p["artifacts"])
	}
	// 无 plan 节点=缺席。
	if planSessionPayload(workflow.RunRecord{}) != nil {
		t.Fatal("无 plan-design 节点的 run 不应投影 planSession 面")
	}
	// sessionId 空转：history 无锚/run 无锚=诚实缺席（不编造会话）。
	r.SessionID = ""
	r.History[2].SessionID = ""
	if got := planSessionPayload(r)["sessionId"]; got != "" {
		t.Fatalf("sessionId 空转应为空，得 %v", got)
	}
}
