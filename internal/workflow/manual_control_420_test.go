// manual_control_420_test.go —— issue #420 追加回归：manual-resume 在引擎 run 锁被长期持有
// 时必须快返回（Busy 诚实回执），不得把 HTTP handler 挂死。
//
// 产线实证（115，be82767）：run 30341 suspended 80min+，POST /v1/workflows/runs/30341/manual-resume
// {"action":"respawn"} 10s+ 无响应 HTTP 000——ManualResume 的 r.mu.Lock 无界等待被滞留写
// 路径占住。修复=进锁预算 800ms（TryLock 轮询），超预算 Busy:true 未受理回执。
package workflow

import (
	"testing"
	"time"
)

// TestManualResumeBusyLockFastReturn 红线：r.mu 被占住时 ManualResume 必须在 1s 内返回
// （Applied=false + Busy=true），且锁释放后重试可正常受理。
func TestManualResumeBusyLockFastReturn(t *testing.T) {
	r := mcRunLog(t, &mcSpawnCapture{})
	id := mcSuspendServiceRun(t, r)

	// 占住 run 锁（等价=引擎写路径滞留持锁）。
	r.mu.Lock()
	release := make(chan struct{})
	go func() {
		<-release
		r.mu.Unlock()
	}()

	done := make(chan ManualOutcome, 1)
	go func() { done <- r.ManualResume(id, "respawn", "console-operator:carol", "") }()
	select {
	case out := <-done:
		if out.Applied {
			t.Fatalf("锁被占住时动作不应受理: %+v", out)
		}
		if !out.Busy {
			t.Fatalf("锁被占住时应回 Busy 词形: %+v", out)
		}
	case <-time.After(time.Second):
		t.Fatalf("ManualResume 锁忙时 1s 未返回——HTTP handler 会被挂死（issue #420 死锁回归）")
	}
	close(release)

	// 锁释放后重试：正常受理（respawn 派发受理词形）。
	out := r.ManualResume(id, "respawn", "console-operator:carol", "")
	if !out.Applied {
		t.Fatalf("锁释放后 respawn 未受理: %+v", out)
	}
}

// TestSweepStaleSuspendedBusyLockSkipsTick sweep goroutine 存活性红线：run 锁被占住时
// SweepStaleSuspended 必须有界返回（跳过本拍），不得把 sweep goroutine 卡死——
// prod 实证：sweep 拍静默停止（候选=0 假象），超阈 suspended run 永不收敛。
func TestSweepStaleSuspendedBusyLockSkipsTick(t *testing.T) {
	r := mcRunLog(t, &mcSpawnCapture{})
	_ = mcSuspendServiceRun(t, r)
	r.mu.Lock()
	release := make(chan struct{})
	go func() {
		<-release
		r.mu.Unlock()
	}()
	defer close(release)

	done := make(chan struct{})
	go func() {
		r.SweepStaleSuspended(30*time.Minute, time.Now().Add(time.Hour), false)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatalf("SweepStaleSuspended 锁忙时未有界返回——sweep goroutine 会被卡死（issue #420）")
	}
}
