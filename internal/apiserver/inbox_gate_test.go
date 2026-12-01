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

const gateInboxSpec = `apiVersion: core/v1
kind: Workflow
metadata: {name: gate-loop, scope: global}
spec:
  approval: {mode: human}
  phases:
    - {name: idle, phase: Idle, unit: connectops}
    - {name: judge, phase: Analyzing, unit: agent}
    - {name: gate, phase: AwaitingApproval, unit: gate}
    - {name: plan, phase: Planning, unit: agent}
    - {name: done, phase: Reporting, unit: agent}
  transitions:
    - {from: Idle, on: advance, to: Analyzing}
    - {from: Analyzing, on: advance, to: AwaitingApproval}
    - {from: AwaitingApproval, on: advance, to: Planning}
    - {from: AwaitingApproval, on: ApprovalGranted, to: Planning}
    - {from: AwaitingApproval, on: ApprovalRejected, to: Failed}
    - {from: Planning, on: advance, to: Reporting}
`

// TestInboxGatePendingRows #183：gate 型（run 审批闸挂起）待批在 inbox 投影有渲染通路
// （kind=workflow pending 行）——行集与计数同源，不再「计数 N 无卡可批」的幽灵计数。
func TestInboxGatePendingRows(t *testing.T) {
	sch := &scheme.Scheme{}
	log := flowbind.NewApprovalLog(nil)
	sync := &flowbind.SyncApprovals{Log: log}
	rl := workflow.NewRunLog(&workflow.RunOptions{Specs: workflow.SpecFunc(func(name string) workflow.SpecView {
		return workflow.DocsSpecs{Lookup: func(string) ([]byte, bool) { return []byte(gateInboxSpec), true }}.ResolveSpec(name)
	})})
	rl.StartRun(workflow.TriggerRecord{Seq: 1, Type: "GhIssueEvent", DedupKey: "gh:t:1", ReceivedAt: time.Now(),
		Route: "workflows/gate-loop", Involved: "Workflow/global/gate-loop"},
		workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "gate-loop"})
	if n := rl.Advance(); n != 1 {
		t.Fatalf("推进应 1 步，得 %d", n)
	}
	if st := rl.State().Runs; len(st) != 1 || st[0].Status != workflow.RunSuspended {
		t.Fatalf("run 应闸挂起: %+v", rl.State())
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
		if k == "workflow" && strings.Contains(dg, "run=1") && strings.Contains(dg, "gate-loop") {
			found = true
		}
	}
	if !found {
		t.Fatalf("#183 闸挂起 run 应出 kind=workflow pending 行: %v", box)
	}
	if cl, _ := box["classes"].(map[string]any); cl != nil {
		if n, _ := cl["ApprovalNeeded"].(float64); n < 1 {
			t.Fatalf("classes.approvalNeeded 应≥1（行集与计数同源）: %v", cl)
		}
	}
}
