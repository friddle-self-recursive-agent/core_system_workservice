// retry42_loop_test.go —— #39 verify retry-develop 循环机械锚：loopCount 投影 + 写穿透
// 恢复 / maxRetryLoops 缺省 2 耗尽收口 / 重修 briefing 带失败上下文 / 声明无该边零翻转。
package workflow

import (
	"strings"
	"testing"
	"time"
)

// retry42Verification #39 验收声明 fixture（onFail=retry-develop，失败条件带 command）。
func retry42Verification(max int) VerificationView {
	return VerificationView{Mode: "both", Connector: "connectops-code-audit", Op: "audit",
		OnFail: EdgeRetryDevelop, MaxRetryLoops: max,
		Conditions: []VerifyConditionView{
			{ID: "lint", Kind: "code", Command: "connectops-code-audit/audit", Required: true},
			{ID: "probe", Kind: "agent", Command: "agent-verify", Required: true},
		}}
}

// retry42Seed 种一条 object 源 run 到 Verifying，声明表含 retry-develop 判断边。
func retry42Seed(t *testing.T, runs *RunLog, v VerificationView, f OnFailedView, e OnEscalateView, rb RollbackView) {
	t.Helper()
	seedAdvance(t, runs, "workflows/retry42-decl", "retry42-decl", Verifying, RunRunning)
	runs.mu.Lock()
	r := &runs.ring[len(runs.ring)-1]
	r.SpecSource = SpecObject
	r.Phases = []string{"Idle", "Analyzing", "Executing", "Verifying", "Reporting"}
	r.Transitions = []TransitionRow{
		{From: "Idle", On: EdgeAdvance, To: "Analyzing"},
		{From: "Analyzing", On: EdgeAdvance, To: "Executing"},
		{From: "Executing", On: EdgeAdvance, To: "Verifying"},
		{From: "Verifying", On: EdgeAdvance, To: "Reporting"},
		{From: "Verifying", On: EdgeRetryDevelop, To: "Executing"},
	}
	r.Verification, r.OnFailed, r.OnEscalate, r.Rollback = v, f, e, rb
	runs.mu.Unlock()
}

// retry42BlockGate 恒卡 Verify 的 gate（失败上下文=note+auditId）。
func retry42BlockGate() VerifyGate {
	return VerifyGateFunc(func(run RunRecord) VerifyVerdict {
		return VerifyVerdict{OK: false, AuditID: "audit-r42", ErrorFindings: 2, Note: "R-PUB-1 违规×2"}
	})
}

// retry42BackToVerifying 回退后人工把相位拨回 Verifying（模拟 developer 重修完成——测试窄化）。
func retry42BackToVerifying(t *testing.T, runs *RunLog) {
	t.Helper()
	runs.mu.Lock()
	r := &runs.ring[len(runs.ring)-1]
	r.Phase, r.Status = string(Verifying), RunRunning
	runs.mu.Unlock()
}

// TestRetry42RetryLoopAndBriefing retry-develop 循环：两拍回退到 Executing，loopCount 递增，
// history 行 on=retry-develop 且 briefing 带失败上下文（note/command/auditId/轮次）。
func TestRetry42RetryLoopAndBriefing(t *testing.T) {
	runs := NewRunLog(nil)
	retry42Seed(t, runs, retry42Verification(0 /* 缺省 2 */), OnFailedView{MaxAttempts: 1},
		OnEscalateView{Action: "pause"}, RollbackView{Policy: RollbackNever})
	runs.opts.VerifyGate = retry42BlockGate()

	for loop := 1; loop <= 2; loop++ {
		if n := runs.Advance(); n != 1 {
			t.Fatalf("第 %d 次 retry-develop 应迁移 1 步，得 %d", loop, n)
		}
		r := runAt(runs, 0)
		if r.Phase != "Executing" || r.Status != RunRunning || r.Retry.LoopCount != loop {
			t.Fatalf("回退应 {Executing, running, loop=%d}: {phase=%s, status=%s, loop=%d}", loop, r.Phase, r.Status, r.Retry.LoopCount)
		}
		hist := r.History[len(r.History)-1]
		if hist.On != EdgeRetryDevelop {
			t.Fatalf("轨迹行应 on=retry-develop: %s", hist.On)
		}
		for _, want := range []string{"轮重修", "R-PUB-1 违规", "connectops-code-audit/audit", "audit-r42"} {
			if !strings.Contains(hist.Note, want) {
				t.Fatalf("briefing 应含 %q：%s", want, hist.Note)
			}
		}
		retry42BackToVerifying(t, runs)
	}
	// 第 3 次：loopCount 已达缺省 2 → 不再回退（收口到 onFailed 退避通路）。
	if n := runs.Advance(); n != 0 {
		t.Fatalf("耗尽后应零迁移，得 %d", n)
	}
	r := runAt(runs, 0)
	if r.Phase != string(Verifying) || r.Retry.LoopCount != 2 {
		t.Fatalf("耗尽原相位保留且 loopCount 封顶 2: %+v", r)
	}
	if hist := r.History[len(r.History)-1]; hist.On != "verify-blocked" {
		t.Fatalf("耗尽应落 onFailed 退避轨迹: %s", hist.On)
	}
}

// TestRetry42RetryLoopPersists loopCount 写穿透 + 恢复：卡一次回退后重开 RunLog，loopCount
// 与回退相位从 Store 往返（不是靠 History 现数——可演化状态列一次 JSON）。
func TestRetry42RetryLoopPersists(t *testing.T) {
	store := newTestStore(t)
	runs := NewRunLog(&RunOptions{Store: store, VerifyGate: retry42BlockGate()})
	retry42Seed(t, runs, retry42Verification(3), OnFailedView{}, OnEscalateView{Action: "pause"}, RollbackView{})
	if n := runs.Advance(); n != 1 {
		t.Fatalf("回退应 1 步，得 %d", n)
	}
	reopened := NewRunLog(&RunOptions{Store: store})
	r := runAt(reopened, 0)
	if r.Retry.LoopCount != 1 || r.Phase != "Executing" {
		t.Fatalf("重启后 loopCount/相位应往返: %+v", r)
	}
	if !r.Verification.Declared() || r.Verification.MaxRetryLoops != 3 {
		t.Fatalf("验收声明应随 run 写穿透恢复: %+v", r.Verification)
	}
}

// TestRetry42MaxRetryLoopsOverride 声明上限 1：仅回退一次，第二次即收口（不再走 retry-develop）。
func TestRetry42MaxRetryLoopsOverride(t *testing.T) {
	runs := NewRunLog(nil)
	retry42Seed(t, runs, retry42Verification(1), OnFailedView{MaxAttempts: 1},
		OnEscalateView{Action: "continue"}, RollbackView{Policy: RollbackNever})
	runs.opts.VerifyGate = retry42BlockGate()
	if n := runs.Advance(); n != 1 {
		t.Fatalf("第 1 次回退应 1 步，得 %d", n)
	}
	retry42BackToVerifying(t, runs)
	if n := runs.Advance(); n != 0 {
		t.Fatalf("上限 1 后应零迁移，得 %d", n)
	}
	r := runAt(runs, 0)
	if r.Retry.LoopCount != 1 || r.Phase != string(Verifying) {
		t.Fatalf("loopCount 应封顶 1 且原相位保留: %+v", r)
	}
}

// TestRetry42NoDeclarationNoFlip 零声明（builtin 旧行为面）：gate 卡 Verify 仍原样保留，
// loopCount 零、无 retry-develop 轨迹（既有 verifygate 语义零翻转）。
func TestRetry42NoDeclarationNoFlip(t *testing.T) {
	runs := NewRunLog(nil)
	seedAdvance(t, runs, "workflows/core-workflow", "core-workflow", Verifying, RunRunning)
	runs.opts.VerifyGate = retry42BlockGate()
	before := len(runAt(runs, 0).History)
	if n := runs.Advance(); n != 0 {
		t.Fatalf("零声明卡 Verify 应零迁移，得 %d", n)
	}
	r := runAt(runs, 0)
	if r.Phase != string(Verifying) || r.Status != RunRunning || r.Retry.LoopCount != 0 {
		t.Fatalf("零声明原样保留: %+v", r)
	}
	if len(r.History) != before {
		t.Fatalf("零声明不添轨迹（既有行为面零翻转）: %d→%d", before, len(r.History))
	}
}

// TestRetry42NoRetryEdgeFallback 声明 onFail=retry-develop 但迁移表无该边=不即兴跳迁，
// 走 onFailed 退避兜底（诚实缺口可见）。
func TestRetry42NoRetryEdgeFallback(t *testing.T) {
	runs := NewRunLog(nil)
	retry42Seed(t, runs, retry42Verification(2), OnFailedView{}, OnEscalateView{}, RollbackView{})
	runs.mu.Lock()
	live := &runs.ring[len(runs.ring)-1]
	live.Transitions = []TransitionRow{
		{From: "Verifying", On: EdgeAdvance, To: "Reporting"}, // 无 retry-develop 行
	}
	runs.mu.Unlock()
	runs.opts.VerifyGate = retry42BlockGate()
	if n := runs.Advance(); n != 0 {
		t.Fatalf("无 retry 边应零迁移，得 %d", n)
	}
	r := runAt(runs, 0)
	if r.Retry.LoopCount != 0 || r.Phase != string(Verifying) {
		t.Fatalf("无 retry 边不回退: %+v", r)
	}
	if r.Retry.FailureAttempts != 1 {
		t.Fatalf("应走 onFailed 退避计数=1: %+v", r.Retry)
	}
}

// TestRetry42BackoffWindowHolds H2 退避窗口内下拍不重审（gate 不被重复调用），到期后再入。
func TestRetry42BackoffWindowHolds(t *testing.T) {
	runs := NewRunLog(nil)
	retry42Seed(t, runs, VerificationView{Mode: "both", OnFail: "block", Conditions: []VerifyConditionView{{ID: "lint", Command: "audit", Required: true}}},
		OnFailedView{Backoff: "30s", MaxAttempts: 3}, OnEscalateView{Action: "pause"}, RollbackView{Policy: RollbackNever})
	calls := 0
	runs.opts.VerifyGate = VerifyGateFunc(func(run RunRecord) VerifyVerdict {
		calls++
		return VerifyVerdict{OK: false, Note: "违规"}
	})
	if n := runs.Advance(); n != 0 || calls != 1 {
		t.Fatalf("首拍卡 Verify：n=%d calls=%d", n, calls)
	}
	if r := runAt(runs, 0); r.Retry.RetryAfter == "" || r.Retry.FailureAttempts != 1 {
		t.Fatalf("应落退避截止+计数: %+v", r.Retry)
	}
	// 退避窗口内：gate 不再调用。
	if n := runs.Advance(); n != 0 || calls != 1 {
		t.Fatalf("退避窗口内应零动作且不再审：n=%d calls=%d", n, calls)
	}
	// 截止过期后（直接改侧车截止为过去）：gate 再审一次。
	runs.mu.Lock()
	r := &runs.ring[len(runs.ring)-1]
	r.Retry.RetryAfter = time.Now().Add(-time.Second).Format(time.RFC3339Nano)
	runs.mu.Unlock()
	if n := runs.Advance(); n != 0 || calls != 2 {
		t.Fatalf("到期后应重审：n=%d calls=%d", n, calls)
	}
}
