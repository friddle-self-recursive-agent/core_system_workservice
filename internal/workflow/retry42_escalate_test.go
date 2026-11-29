// retry42_escalate_test.go —— H2/H3 升级链：onFailed maxAttempts 耗尽 → onEscalate
// pause/finish-tick/continue 三策略 + Paused 侧轨态 + Resume 还原 + EscalateTo/Notify 上报。
package workflow

import (
	"testing"
)

// retry42EscalateSeed 种一条失败出路声明齐备的 run（onFail=block 不走 retry 回退，直接
// 进 onFailed 退避→升级）。
func retry42EscalateSeed(t *testing.T, runs *RunLog, f OnFailedView, e OnEscalateView) {
	t.Helper()
	retry42Seed(t, runs, VerificationView{Mode: "both", OnFail: "block",
		Conditions: []VerifyConditionView{{ID: "lint", Command: "audit", Required: true}}},
		f, e, RollbackView{Policy: RollbackNever})
	runs.opts.VerifyGate = retry42BlockGate()
}

// TestRetry42EscalatePauseAndResume pause：maxAttempts 耗尽 → 立即 Paused 挂起（侧轨态），
// EscalateResume 还原原相位并翻回 running；重复 Resume=零动作。
func TestRetry42EscalatePauseAndResume(t *testing.T) {
	runs := NewRunLog(nil)
	retry42EscalateSeed(t, runs, OnFailedView{MaxAttempts: 1, EscalateTo: "role/ops-lead", EscalateNotify: "bind-role"},
		OnEscalateView{Action: "pause", Notify: "bind-role"})
	var reports []escalateNote
	runs.opts.OnEscalate = func(run RunRecord, reason, target, notify string) {
		reports = append(reports, escalateNote{run: run, reason: reason, target: target, notify: notify})
	}
	// 第 1 拍：退避计数 1；第 2 拍：耗尽 → 升级暂停。
	runs.Advance()
	runs.Advance()
	r := runAt(runs, 0)
	if Phase(r.Phase) != Paused || r.Status != RunSuspended || r.SuspendWhy != SuspendEscalate || r.Retry.PausedFrom != string(Verifying) {
		t.Fatalf("升级应落 {Paused, suspended, escalate, from=Verifying}: %+v", r)
	}
	if len(reports) != 1 || reports[0].target != "role/ops-lead" || reports[0].notify != "bind-role" {
		t.Fatalf("OnEscalate 应上报一次且携 target/notify: %+v", reports)
	}
	if !runs.EscalateResume(r.Run) {
		t.Fatalf("Resume 应命中")
	}
	r = runAt(runs, 0)
	if r.Phase != string(Verifying) || r.Status != RunRunning || r.SuspendWhy != "" || r.Retry.PausedFrom != "" {
		t.Fatalf("Resume 应还原 {Verifying, running}: %+v", r)
	}
	if hist := r.History[len(r.History)-1]; hist.On != "escalate-resume" {
		t.Fatalf("恢复应留轨迹: %s", hist.On)
	}
	if runs.EscalateResume(r.Run) {
		t.Fatalf("重复 Resume=零动作")
	}
}

// TestRetry42EscalateFinishTick finish-tick：升级拍只记 pending 不停；下一拍入口才暂停。
func TestRetry42EscalateFinishTick(t *testing.T) {
	runs := NewRunLog(nil)
	retry42EscalateSeed(t, runs, OnFailedView{MaxAttempts: 1}, OnEscalateView{Action: "finish-tick"})
	runs.Advance() // 退避计数
	runs.Advance() // 升级=记 pending
	middle := runAt(runs, 0)
	if Phase(middle.Phase) == Paused || middle.Retry.EscalatePending == "" {
		t.Fatalf("finish-tick 升级拍应仍原相位+待停标记: %+v", middle)
	}
	runs.Advance() // 下一拍入口收口
	r := runAt(runs, 0)
	if Phase(r.Phase) != Paused || r.Status != RunSuspended || r.Retry.EscalatePending != "" {
		t.Fatalf("下拍应暂停且清 pending: %+v", r)
	}
	if !runs.EscalateResume(r.Run) {
		t.Fatalf("finish-tick 暂停也应可 Resume")
	}
}

// TestRetry42EscalateContinue continue：只上报不停（原相位 running），不落 Paused。
func TestRetry42EscalateContinue(t *testing.T) {
	runs := NewRunLog(nil)
	retry42EscalateSeed(t, runs, OnFailedView{MaxAttempts: 1}, OnEscalateView{Action: "continue"})
	reported := 0
	runs.opts.OnEscalate = func(run RunRecord, reason, target, notify string) { reported++ }
	runs.Advance()
	runs.Advance()
	r := runAt(runs, 0)
	if Phase(r.Phase) != Verifying || r.Status != RunRunning || r.Retry.PausedFrom != "" {
		t.Fatalf("continue 应只上报不停: %+v", r)
	}
	if reported != 1 {
		t.Fatalf("continue 仍应上报一次，得 %d", reported)
	}
	if runs.EscalateResume(r.Run) {
		t.Fatalf("continue 未暂停，Resume 应零动作")
	}
}

// TestRetry42MaxAttemptsHook onFailed.maxAttempts 消费：未到次数只退避不升级；到次数才升级。
func TestRetry42MaxAttemptsHook(t *testing.T) {
	runs := NewRunLog(nil)
	retry42EscalateSeed(t, runs, OnFailedView{MaxAttempts: 3}, OnEscalateView{Action: "pause"})
	escalated := 0
	runs.opts.OnEscalate = func(run RunRecord, reason, target, notify string) { escalated++ }
	for i := 1; i <= 3; i++ {
		runs.Advance()
		if r := runAt(runs, 0); Phase(r.Phase) == Paused {
			t.Fatalf("第 %d 次失败不应升级（maxAttempts=3）", i)
		}
	}
	runs.Advance() // 第 4 次：耗尽
	if escalated != 1 || Phase(runAt(runs, 0).Phase) != Paused {
		t.Fatalf("第 4 次应升级暂停：escalated=%d", escalated)
	}
}
