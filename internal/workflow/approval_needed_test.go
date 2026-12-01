// approval_needed_test.go —— issue #168 引擎验收：闸锚挂起同拍上报 ApprovalNeeded
// （involved/run/dedup 由装配层承载，本测只验引擎代次门控）+ 重挂新代次重新上报。
package workflow

import (
	"testing"
)

func TestApprovalNeededHookOnGateSuspendAndRegeneration(t *testing.T) {
	var got []RunRecord
	runs := NewRunLog(&RunOptions{OnApprovalNeeded: func(run RunRecord) { got = append(got, run) }})
	seedAdvance(t, runs, "workflows/bug-lifecycle", "bug-lifecycle", Analyzing, RunRunning)

	// ① 落闸锚挂起同拍上报一次；后续拍重复扫面不重发（代次防重）。
	runs.Advance()
	if r := runAt(runs, 0); r.Phase != string(AwaitingApproval) || r.Status != RunSuspended {
		t.Fatalf("run 应停闸锚挂起: {phase=%s,status=%s}", r.Phase, r.Status)
	}
	if len(got) != 1 || got[0].Run != 1 || got[0].Workflow != "bug-lifecycle" {
		t.Fatalf("首次挂起应上报一条带 run/workflow 锚的回调: %+v", got)
	}
	runs.Advance()
	if len(got) != 1 {
		t.Fatalf("同代次重复扫面不得重发: 回调=%d", len(got))
	}

	// ② 批准续行→离开闸锚；再次挂起=新代次重新上报（旧判定不挡新审批）。
	runs.ResumeSignal(TriggerRecord{Type: SignalResume, Involved: "Workflow/global/bug-lifecycle", TargetRun: 1})
	if r := runAt(runs, 0); r.Status != RunRunning {
		t.Fatalf("批准应续行: status=%s", r.Status)
	}
	if len(got) != 1 {
		t.Fatalf("续行不应上报挂起事件: 回调=%d", len(got))
	}
	runs.ResumeSignal(TriggerRecord{Type: SignalSuspend, Involved: "Workflow/global/bug-lifecycle", TargetRun: 1})
	if len(got) != 2 || got[1].Run != 1 {
		t.Fatalf("重挂应再上报一条（新代次）: 回调=%+v", got)
	}
	// 旧 ApprovalGranted 在账不影响新一轮批准（引擎只看现势挂起态）。
	runs.ResumeSignal(TriggerRecord{Type: SignalResume, Involved: "Workflow/global/bug-lifecycle", TargetRun: 1})
	if r := runAt(runs, 0); r.Status != RunRunning {
		t.Fatalf("重挂后的批准应生效: status=%s", r.Status)
	}
	if len(got) != 2 {
		t.Fatalf("续行不重复上报: 回调=%d", len(got))
	}
}

func TestApprovalNeededHookNilZeroFlip(t *testing.T) {
	// 钩子缺席=既有行为零翻转：挂起/续行照旧，无 panic 无计数面变化。
	runs := NewRunLog(nil)
	seedAdvance(t, runs, "workflows/bug-lifecycle", "bug-lifecycle", Analyzing, RunRunning)
	runs.Advance()
	if r := runAt(runs, 0); r.Status != RunSuspended {
		t.Fatalf("无钩子时挂起行为不变: status=%s", r.Status)
	}
}
