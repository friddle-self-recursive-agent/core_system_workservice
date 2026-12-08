package apiserver

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// TestInboxEscalatePendingRows #318：escalate-pause 停等 run（Paused+escalate）在 inbox
// 投影有渲染通路（kind=escalate pending 行，带 run 号深链 #/approvals/<run>）——升级停等
// 不再零卡片零动作入口（此前只能 API 逐条处理）。行集与计数同源不翻倍。
func TestInboxEscalatePendingRows(t *testing.T) {
	sch := &scheme.Scheme{}
	log := flowbind.NewApprovalLog(nil)
	sync := &flowbind.SyncApprovals{Log: log}
	rl := workflow.NewRunLog(&workflow.RunOptions{})
	rl.StartRun(workflow.TriggerRecord{Seq: 1, Type: "GhIssueEvent", DedupKey: "gh:esc:1", ReceivedAt: time.Now(),
		Route: "workflows/esc-loop", Involved: "Workflow/global/esc-loop"},
		workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "esc-loop"})
	// 嵌套派发占位短路=既有 escalate-pause 落点（fanout.go NestedSpawnBlocked——
	// 相位切 Paused、SuspendWhy=escalate、blocked-with-cause 落轨迹）。
	if !rl.NestedSpawnBlocked(1, "占位短路：上溯无 Repository 锚，不派发会话（#318 夹具）") {
		t.Fatalf("NestedSpawnBlocked 应命中")
	}
	var hit *workflow.RunRecord
	for i := range rl.State().Runs {
		r := rl.State().Runs[i]
		if r.Status == workflow.RunSuspended && r.SuspendWhy == workflow.SuspendEscalate {
			hit = &rl.State().Runs[i]
			break
		}
	}
	if hit == nil {
		t.Fatalf("夹具应产 escalate 停等 run: %+v", rl.State())
	}
	ts := httptest.NewServer(New(sch, nil, nil, nil, workflow.NewTriggerHub(nil), rl, nil, nil, nil,
		WithInboxFace(sync)))
	defer ts.Close()
	code, box := get(t, ts, "/v1/inbox")
	if code != 200 {
		t.Fatalf("inbox 应 200，得 %d", code)
	}
	items, _ := box["items"].([]any)
	found := false
	for _, it := range items {
		row, _ := it.(map[string]any)
		k, _ := row["kind"].(string)
		dg, _ := row["digest"].(string)
		if k == "escalate" && strings.Contains(dg, "升级停等") {
			found = true
		}
	}
	if !found {
		t.Fatalf("#318 escalate 停等 run 应出 kind=escalate pending 行: %v", box["items"])
	}
	if cl, _ := box["classes"].(map[string]any); cl != nil {
		if n, _ := cl["ApprovalNeeded"].(float64); n < 1 {
			t.Fatalf("classes.ApprovalNeeded 应≥1（行集与计数同源）: %v", cl)
		}
	}
}
