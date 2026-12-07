package workflow

import (
	"testing"
	"time"
)

// escFixture escalate 停等夹具（与 fanout_nested291 同构：Planning+fanout 挂起 →
// NestedSpawnBlocked → Paused+escalate，PausedFrom=Planning）。
func escFixture(workflowName string) *RunLog {
	runs := NewRunLog(nil)
	runs.mu.Lock()
	defer runs.mu.Unlock()
	runs.ring = []RunRecord{
		{
			Run: 1, Workflow: workflowName, SpecSource: "object",
			Phases:      []string{"Idle", "Planning", "Reporting"},
			Transitions: []TransitionRow{{From: "Idle", On: EdgeAdvance, To: "Planning"}, {From: "Planning", On: EdgeFanoutComplete, To: "Reporting"}},
			Phase:       "Planning",
			Status:      RunSuspended,
			SuspendWhy:  SuspendFanout,
			StartedAt:   time.Now(),
		},
	}
	return runs
}

// TestEscalateRejectTerminal #318：escalate 停等 run（Paused+escalate）的 ApprovalRejected
// =终态 Failed（人裁「不要继续」）——此前 reject 分支只查表 AwaitingApproval 相位的驳回边，
// Paused 行零动作（审批屏驳不动、引擎也没口子）。批准侧=既有 EscalateResume（对照不回归）。
func TestEscalateRejectTerminal(t *testing.T) {
	runs := escFixture("w1")
	if !runs.NestedSpawnBlocked(1, "占位短路（#318 夹具）") {
		t.Fatalf("NestedSpawnBlocked 应命中")
	}
	r := runs.State().Runs[0]
	if r.Status != RunSuspended || r.SuspendWhy != SuspendEscalate || Phase(r.Phase) != Paused {
		t.Fatalf("夹具应升级挂起: {status=%s why=%s phase=%s}", r.Status, r.SuspendWhy, r.Phase)
	}
	// 驳回=定向 run 号（审批屏事件同词形：involved 锚 + targetRun）。
	runs.ResumeSignal(TriggerRecord{Seq: 2, Type: "ApprovalRejected", ReceivedAt: time.Now(),
		Involved: "Workflow/global/w1", TargetRun: 1, Actor: "console-operator", Note: "不要继续"})
	r = runs.State().Runs[0]
	if r.Status != RunFailed || Phase(r.Phase) != Failed || r.SuspendWhy != "" {
		t.Fatalf("驳回后应终态 Failed: {status=%s phase=%s why=%s}", r.Status, r.Phase, r.SuspendWhy)
	}
	if len(r.History) == 0 || r.History[len(r.History)-1].On != EdgeEscalateRejected {
		t.Fatalf("驳回应落 escalate-rejected 轨迹行: %+v", r.History)
	}
	if len(r.Interventions) == 0 || r.Interventions[len(r.Interventions)-1].Actor != "console-operator" {
		t.Fatalf("驳回应落人工介入点: %+v", r.Interventions)
	}
}

// TestEscalateResumeStillWorks #318 对照：批准侧 EscalateResume 既有通路不回归（定向批准
// 事件=审批屏发布的同词形——involved 锚 + targetRun）。
func TestEscalateResumeStillWorks(t *testing.T) {
	runs := escFixture("w2")
	if !runs.NestedSpawnBlocked(1, "占位短路（#318 夹具）") {
		t.Fatalf("NestedSpawnBlocked 应命中")
	}
	runs.ResumeSignal(TriggerRecord{Seq: 2, Type: "ApprovalGranted", ReceivedAt: time.Now(),
		Involved: "Workflow/global/w2", TargetRun: 1, Actor: "console-operator"})
	r := runs.State().Runs[0]
	if r.Status != RunRunning || r.SuspendWhy != "" || Phase(r.Phase) != "Planning" {
		t.Fatalf("批准后应回 running（PausedFrom=Planning 还原）: {status=%s why=%s phase=%s}", r.Status, r.SuspendWhy, r.Phase)
	}
}
