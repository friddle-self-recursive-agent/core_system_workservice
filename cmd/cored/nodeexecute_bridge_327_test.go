package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestNodeExecuteAuditState_Run28368GrantMemoryAndApprovals(t *testing.T) {
	rt, err := runtimestore.Open("sqlite", filepath.Join(t.TempDir(), "rt.db"))
	if err != nil {
		t.Fatalf("打开 runtimestore 失败: %v", err)
	}
	defer rt.Close()

	// 写入 #326 28368 场景：grant-memory 已放行，节点到达 3 个（Analyzing/AwaitingApproval/Executing）。
	histJSON, _ := json.Marshal([]workflow.HistoryRow{
		{From: "Idle", To: "Analyzing", On: "advance", At: "2026-12-07T01:00:00Z"},
		{From: "Analyzing", To: "AwaitingApproval", On: "advance", At: "2026-12-07T01:01:00Z"},
		{From: "AwaitingApproval", To: "AwaitingApproval", On: workflow.EdgeGrantRemembered, Actor: "grant-memory", At: "2026-12-07T01:01:01Z", Note: "授权记忆放行"},
	})
	ivJSON, _ := json.Marshal([]workflow.HumanIntervention{
		{Kind: workflow.InterventionGrantRemembered, Phase: "AwaitingApproval", Actor: "grant-memory", At: "2026-12-07T01:01:01Z"},
	})
	specJSON, _ := json.Marshal(map[string]string{
		"suspendWhy":    "",
		"interventions": string(ivJSON),
	})
	if err := rt.AppendRun(runtimestore.RunRow{
		Run:         28368,
		Workflow:    "builtin-devops-core",
		Phase:       "AwaitingApproval",
		Status:      workflow.RunSuspended,
		Involved:    "Repository/global/core_system_workservice#326",
		HistoryJSON: string(histJSON),
		SpecJSON:    string(specJSON),
	}); err != nil {
		t.Fatalf("写入 run 28368 失败: %v", err)
	}

	// 写入一条真正等待人工审批的 run 28369（无放行事件）。
	histPending, _ := json.Marshal([]workflow.HistoryRow{
		{From: "Idle", To: "AwaitingApproval", On: "advance", At: "2026-12-07T02:00:00Z"},
	})
	if err := rt.AppendRun(runtimestore.RunRow{
		Run:         28369,
		Workflow:    "builtin-devops-core",
		Phase:       "AwaitingApproval",
		Status:      workflow.RunSuspended,
		HistoryJSON: string(histPending),
		SpecJSON:    `{"suspendWhy":""}`,
	}); err != nil {
		t.Fatalf("写入 run 28369 失败: %v", err)
	}

	provider := &nodeExecuteAuditState{rtStore: rt}

	st28368, err := provider.StateForRoute(context.Background(), "#/wf/builtin-devops-core/r/28368")
	if err != nil {
		t.Fatalf("StateForRoute(28368) 失败: %v", err)
	}
	if st28368 == nil {
		t.Fatal("StateForRoute(28368) 返回 nil")
	}
	if st28368.RunID != 28368 || !st28368.HasGrantMemoryRelease() || st28368.PendingApprovals != 0 || st28368.ReachedNodes != 3 {
		t.Fatalf("run 28368 服务端状态投影不符: %+v", st28368)
	}

	st28369, err := provider.StateForRoute(context.Background(), "#/wf/builtin-devops-core/r/28369")
	if err != nil || st28369 == nil {
		t.Fatalf("StateForRoute(28369) 失败: st=%+v err=%v", st28369, err)
	}
	if st28369.PendingApprovals != 1 || st28369.HasReleaseEvent() || st28369.ReachedNodes != 2 {
		t.Fatalf("待人工审批 run 28369 应 PendingApprovals=1 无放行事件，实得: %+v", st28369)
	}
}
