package apiserver

// tasks_union_test.go —— #184 聚合扩源单测：runs 非终态投影→任务行映射（机械映射逐态断言
// + 终态不投影 + source chip 词形）。
import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func runRec(run int64, wf, phase, status, suspendWhy string) workflow.RunRecord {
	return workflow.RunRecord{
		Run: run, Workflow: wf, Phase: phase, Status: status, SuspendWhy: suspendWhy,
		Agent: "ag", SessionID: "sess-1",
	}
}

func TestRunTaskRowsMapping(t *testing.T) {
	st := workflow.RunState{Runs: []workflow.RunRecord{
		runRec(522, "gh-issue-trigger", "Building", workflow.RunRunning, ""),
		runRec(494, "gh-issue-trigger", "AwaitingApproval", workflow.RunSuspended, ""),
		runRec(508, "developer-chain", "Verifying", workflow.RunSuspended, "service"),
		runRec(530, "agent-release", "Idle", workflow.RunTriggered, ""),
		runRec(531, "agent-release", "Deploying", workflow.RunFailed, ""),
		runRec(554, "agent-release", "Reporting", workflow.RunConverged, ""),
	}}
	rows := runTaskRows(st)
	if len(rows) != 5 {
		t.Fatalf("终态 converged 不投影，应 5 行得 %d: %+v", len(rows), rows)
	}
	byName := map[string]taskRow{}
	for _, r := range rows {
		byName[r.Name] = r
	}
	if r := byName["run522"]; r.Phase != "running" || r.Source != "run" || r.Run != 522 || r.WorkflowRef != "Workflow/global/gh-issue-trigger" {
		t.Fatalf("running 映射不符: %+v", r)
	}
	if r := byName["run494"]; r.Phase != "blocked" || r.Source != "approval" {
		t.Fatalf("AwaitingApproval 应 blocked(等人/approval chip): %+v", r)
	}
	if r := byName["run508"]; r.Phase != "running" || r.SuspendWhy != "service" {
		t.Fatalf("service 在途应 running+suspendWhy chip: %+v", r)
	}
	if r := byName["run530"]; r.Phase != "queued" {
		t.Fatalf("triggered 应 queued(排队): %+v", r)
	}
	if r := byName["run531"]; r.Phase != "failed" {
		t.Fatalf("failed 应 failed(卡住): %+v", r)
	}
	if r := byName["run522"]; r.Agent != "ag" || r.AgentSession != "sess-1" {
		t.Fatalf("深链锚（agent/session）应随行: %+v", r)
	}
}

func TestRunTaskRowsEmptyState(t *testing.T) {
	if rows := runTaskRows(workflow.RunState{}); len(rows) != 0 {
		t.Fatalf("零 run=零行（四组空态只在引擎真无事时出现）: %+v", rows)
	}
}

func TestTaskRowSourceChipDefault(t *testing.T) {
	// taskRowOf 既有 Task 对象行：Source 缺省空→handler 置 task chip（词形闭合集）。
	if taskSourceTask != "task" || taskSourceRun != "run" || taskSourceApproval != "approval" {
		t.Fatalf("source chip 词形漂移: %s/%s/%s", taskSourceTask, taskSourceRun, taskSourceApproval)
	}
}
