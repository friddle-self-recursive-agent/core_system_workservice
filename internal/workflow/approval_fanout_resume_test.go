// approval_fanout_resume_test.go —— #146 批闸闭环：ApprovalGranted 定向到扇出挂起父 run
// 时驱动 fanout resume（子 run 闸锚续行 + join 收敛），幂等；此前批准只作用本尊
// AwaitingApproval run，父 run 子链无人续跑（run412 suspended 15m+ 活体）。
package workflow

import (
	"testing"
	"time"
)

// resumeFanoutFixture 父 run #1 扇出挂起（SubRuns=#2 spawned）+ 子 run #2 闸锚挂起。
func resumeFanoutFixture() *RunLog {
	runs := NewRunLog(nil)
	runs.mu.Lock()
	defer runs.mu.Unlock()
	runs.ring = []RunRecord{
		{
			Run: 1, Workflow: "gh-issue-trigger", SpecSource: "object",
			Phases:         []string{"Idle", "Planning", "Reporting"},
			Transitions:    []TransitionRow{{From: "Idle", On: EdgeAdvance, To: "Planning"}, {From: "Planning", On: EdgeFanoutComplete, To: "Reporting"}},
			Phase:          "Planning",
			Status:         RunSuspended,
			SuspendWhy:     SuspendFanout,
			SubRuns:        []SubRunRef{{Run: 2, ItemKey: "146", Status: SubRunSpawned}},
			StartedAt:      time.Now(),
		},
		{
			Run: 2, Workflow: "gh-issue-trigger", SpecSource: "object", ParentRun: 1,
			Phases:      []string{"Idle", "Planning", "AwaitingApproval", "Executing"},
			Transitions: []TransitionRow{{From: "AwaitingApproval", On: SignalResume, To: string(Executing)}},
			Phase:       string(AwaitingApproval),
			Status:      RunSuspended,
			StartedAt:   time.Now(),
		},
	}
	return runs
}

func TestApprovalGrantedResumesFanoutChildren(t *testing.T) {
	runs := resumeFanoutFixture()
	rec := TriggerRecord{Type: SignalResume, EventID: "ev-146", Involved: "Workflow/global/gh-issue-trigger", TargetRun: 1}

	runs.ResumeSignal(rec)
	if c := runAt(runs, 1); c.Phase != string(Executing) || c.Status != RunRunning {
		t.Fatalf("批准应驱动扇出子 run 闸锚续行到 {Executing,running}: {phase=%s,status=%s}", c.Phase, c.Status)
	}
	if p := runAt(runs, 0); p.Status != RunSuspended || p.SuspendWhy != SuspendFanout {
		t.Fatalf("子 run 未终态时父 run 应保持扇出挂起: {status=%s,why=%s}", p.Status, p.SuspendWhy)
	}
	if got := runs.State().SignalMissed; got != 0 {
		t.Fatalf("定向命中不应记零作用: SignalMissed=%d", got)
	}

	// 幂等：重复批准不再迁移已续行的子 run。
	runs.ResumeSignal(rec)
	if c := runAt(runs, 1); c.Phase != string(Executing) || c.Status != RunRunning {
		t.Fatalf("重复批准应零动作（幂等）: {phase=%s,status=%s}", c.Phase, c.Status)
	}

	// 子 run 终态后重复批准同拍完成父 join（suspended→running 收敛）。
	runs.mu.Lock()
	runs.ring[1].Status = RunConverged
	runs.ring[0].SubRuns[0].Status = SubRunConverged
	runs.mu.Unlock()
	runs.ResumeSignal(rec)
	if p := runAt(runs, 0); p.Phase != "Reporting" || p.Status != RunRunning || p.SuspendWhy != "" {
		t.Fatalf("全子 run 终态后批准应完成父 join 到 {Reporting,running}: {phase=%s,status=%s,why=%s}", p.Phase, p.Status, p.SuspendWhy)
	}
}
