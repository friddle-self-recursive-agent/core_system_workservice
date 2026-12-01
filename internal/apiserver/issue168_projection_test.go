// issue168_projection_test.go —— #168 读面契约：snapshot.runs.recent 不漏闸锚挂起行
// （owner/suspendWhy 随行）+ 事件归档行带 run 一等锚（console 精确出队不再退化同锚匹配）。
package apiserver

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestIssue168RunsSummaryKeepsSuspendedGateRunOutOfWindow(t *testing.T) {
	runs := make([]workflow.RunRecord, 12)
	for i := range runs {
		runs[i] = workflow.RunRecord{Run: int64(i + 1), Workflow: "gh-issue-trigger", Phase: "Executing", Status: workflow.RunRunning}
	}
	// #492 位于最近 10 条窗口之外，但仍是 AwaitingApproval 挂起待批。
	runs[0] = workflow.RunRecord{Run: 492, Workflow: "gh-issue-trigger", Phase: string(workflow.AwaitingApproval),
		Status: workflow.RunSuspended, Owner: "global", SuspendWhy: ""}
	out := runsSummary(workflow.RunState{Runs: runs})
	recent, ok := out["recent"].([]map[string]any)
	if !ok {
		t.Fatalf("recent 载荷形态漂移: %T", out["recent"])
	}
	var hit map[string]any
	for _, row := range recent {
		if row["run"] == int64(492) {
			hit = row
			break
		}
	}
	if hit == nil {
		t.Fatalf("窗口外挂起 run #492 应在快照 recent 内（共 %d 行）", len(recent))
	}
	if hit["phase"] != string(workflow.AwaitingApproval) || hit["status"] != workflow.RunSuspended || hit["owner"] != "global" {
		t.Fatalf("挂起行字段不契约: %+v", hit)
	}
	if _, ok := hit["suspendWhy"]; !ok {
		t.Fatalf("挂起行应带 suspendWhy 字段（非闸挂起过滤同源）: %+v", hit)
	}
}

func TestIssue168EventRowProjectsRunAnchor(t *testing.T) {
	sch, err := scheme.Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml, spec: {version: string}}
  eventTypes: []
`))
	if err != nil {
		t.Fatal(err)
	}
	row := eventRowOf(sch, opslog.EventLog{EventID: "e-492", Type: "ApprovalNeeded", Involved: "Workflow/global/gh-issue-trigger", Run: 492})
	if got := row["run"]; got != int64(492) {
		t.Fatalf("事件归档行 run 锚=%v, 要 492", got)
	}
}
