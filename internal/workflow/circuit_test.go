// circuit_test.go —— 熔断闸引擎消费机读锚（T-ENG-01，workflow.md §9f）：
//   - 3 连败 → 熔断（timer 拍抑制 + Escalate 词形一次 + run history 轨迹行）；
//   - 冷却窗过后半开放行一拍；试探收束=复位；试探失败=复断（generation+1）；
//   - 事件来源触发零作用（只闸 timer 直投）。
package workflow

import (
	"strings"
	"testing"
	"time"
)

func circuitTimerRec(seq int64) TriggerRecord {
	return TriggerRecord{
		Seq: seq, Route: "workflows/circ-wf", Source: "timer", Type: TypeTimerTick,
		ReceivedAt: time.Now().UTC(),
	}
}

func circuitFailRun(t *testing.T, r *RunLog, seq int64) StartOutcome {
	t.Helper()
	out := r.StartRunOutcome(circuitTimerRec(seq), ExecutorBinding{})
	if !out.Accepted {
		t.Fatalf("run %d 受理应成功（reason=%s）", seq, out.Reason)
	}
	var q []CircuitBreakNote
	r.mu.Lock()
	for i := range r.ring {
		if r.ring[i].Run == out.RunID {
			r.ring[i].Status = RunFailed
		}
	}
	r.circuitSweepLocked(&q)
	r.mu.Unlock()
	if len(q) > 0 {
		if r.opts.OnCircuitBroken == nil {
			r.opts.OnCircuitBroken = func(CircuitBreakNote) {}
		}
		for _, n := range q {
			r.opts.OnCircuitBroken(n)
		}
	}
	return out
}

func circuitConvergeRun(t *testing.T, r *RunLog, runID int64) {
	t.Helper()
	var q []CircuitBreakNote
	r.mu.Lock()
	for i := range r.ring {
		if r.ring[i].Run == runID {
			r.ring[i].Status = RunConverged
		}
	}
	r.circuitSweepLocked(&q)
	r.mu.Unlock()
}

// TestCircuitBreakerTripAndSuppress 3 连败 → 熔断：timer 拍抑制、Escalate 词形、计数与轨迹行。
func TestCircuitBreakerTripAndSuppress(t *testing.T) {
	var notes []CircuitBreakNote
	r := NewRunLog(&RunOptions{
		RingSize: 64,
		CircuitBreaker: CircuitBreakerOptions{
			Enabled:  true,
			Resolver: CircuitBreakerFunc(func(string) (CircuitBreakerSpec, bool) { return CircuitBreakerSpec{}, false }), // 未声明=强制默认 3/escalate/30m
		},
	})
	r.opts.OnCircuitBroken = func(n CircuitBreakNote) { notes = append(notes, n) }

	for i := 0; i < 3; i++ {
		circuitFailRun(t, r, int64(i+1))
	}
	r.mu.Lock()
	st := r.circuit["circ-wf"]
	broken := st.broken
	histBroken := 0
	for i := range r.ring {
		for _, h := range r.ring[i].History {
			if h.On == EdgeCircuitBroken {
				histBroken++
			}
		}
	}
	r.mu.Unlock()
	if !broken || st.failures != 3 || st.generation != 1 {
		t.Fatalf("3 连败应熔断：broken=%v failures=%d gen=%d", broken, st.failures, st.generation)
	}
	if len(notes) != 1 {
		t.Fatalf("Escalate 词形应恰一次（同代次），实得 %d", len(notes))
	}
	n := notes[0]
	if n.DedupKey != "circuit-broken:circ-wf:1" {
		t.Fatalf("上报词形不符：dedup=%s", n.DedupKey)
	}
	// scope 段由装配侧兜底（engine note.Scope 空 → hook 兜底 global）——引擎只留空位。
	if n.Scope != "" {
		t.Fatalf("engine note.Scope 应留空由装配兜底，实得 %q", n.Scope)
	}

	// 第 4 拍 timer：冷却窗内 → 抑制（受理词形 circuit-broken + 轨迹行 + 计数）。
	out := r.StartRunOutcome(circuitTimerRec(9), ExecutorBinding{})
	if out.Accepted || out.Reason != StartReasonCircuit {
		t.Fatalf("熔断态 timer 拍应抑制：accepted=%v reason=%s", out.Accepted, out.Reason)
	}
	if st := r.State(); st.CircuitBroken != 1 {
		t.Fatalf("circuitBroken 计数应=1，实得 %d", st.CircuitBroken)
	}
	r.mu.Lock()
	histAfter := 0
	for i := range r.ring {
		for _, h := range r.ring[i].History {
			if h.On == EdgeCircuitBroken && strings.Contains(h.Note, "抑制") {
				histAfter++
			}
		}
	}
	r.mu.Unlock()
	if histAfter == 0 {
		t.Fatal("被抑制拍应在最近终态 run 落 circuit-broken 轨迹行")
	}

	// 事件来源触发零作用：熔断态下事件来源照常受理（只闸 timer 直投）。
	ev := circuitTimerRec(10)
	ev.Source = "connector"
	ev.Type = "GhIssueEvent"
	if out := r.StartRunOutcome(ev, ExecutorBinding{}); !out.Accepted {
		t.Fatalf("事件来源触发不应被熔断闸抑制：reason=%s", out.Reason)
	}
}

// TestCircuitBreakerHalfOpen 冷却窗过后半开：放行一拍；试探收束=复位；试探失败=复断换代。
func TestCircuitBreakerHalfOpen(t *testing.T) {
	r := NewRunLog(&RunOptions{RingSize: 64, CircuitBreaker: CircuitBreakerOptions{Enabled: true}})
	r.opts.OnCircuitBroken = func(CircuitBreakNote) {}
	for i := 0; i < 3; i++ {
		circuitFailRun(t, r, int64(i+1))
	}
	// 冷却窗拨到已过（缺省 30m）。
	r.mu.Lock()
	r.circuit["circ-wf"].brokenAt = time.Now().Add(-31 * time.Minute)
	r.mu.Unlock()

	// 半开：放行本拍试探。
	first := r.StartRunOutcome(circuitTimerRec(11), ExecutorBinding{})
	if !first.Accepted {
		t.Fatalf("半开应放行试探拍：reason=%s", first.Reason)
	}
	// 试探在途：后续 timer 拍仍抑制（一次只放一拍）。
	if out := r.StartRunOutcome(circuitTimerRec(12), ExecutorBinding{}); out.Accepted {
		t.Fatal("半开在途时后续 timer 拍应抑制")
	}
	// 试探 run 收束 → 复位退出熔断。
	circuitConvergeRun(t, r, first.RunID)
	r.mu.Lock()
	st := r.circuit["circ-wf"]
	reset := !st.broken && !st.halfOpen && st.failures == 0
	r.mu.Unlock()
	if !reset {
		t.Fatal("试探收束应复位熔断态")
	}
	if out := r.StartRunOutcome(circuitTimerRec(13), ExecutorBinding{}); !out.Accepted {
		t.Fatalf("复位后 timer 拍应照常受理：reason=%s", out.Reason)
	}

	// 复断路径：复位后再 3 连败熔断（generation=2）→ 冷却过后半开试探又失败 → 重新熔断 gen=3。
	for i := 14; i < 17; i++ {
		circuitFailRun(t, r, int64(i))
	}
	r.mu.Lock()
	gen := r.circuit["circ-wf"].generation
	r.circuit["circ-wf"].brokenAt = time.Now().Add(-31 * time.Minute)
	r.mu.Unlock()
	if gen != 2 {
		t.Fatalf("第二次熔断 generation 应=2，实得 %d", gen)
	}
	retry := r.StartRunOutcome(circuitTimerRec(20), ExecutorBinding{})
	if !retry.Accepted {
		t.Fatal("复断后半开应放行试探拍")
	}
	var q []CircuitBreakNote
	r.mu.Lock()
	for i := range r.ring {
		if r.ring[i].Run == retry.RunID {
			r.ring[i].Status = RunFailed
		}
	}
	r.circuitSweepLocked(&q)
	st2 := r.circuit["circ-wf"]
	r.mu.Unlock()
	if !st2.broken || st2.generation != 3 || len(q) != 1 || q[0].DedupKey != "circuit-broken:circ-wf:3" {
		t.Fatalf("试探失败应复断换代：broken=%v gen=%d notes=%d", st2.broken, st2.generation, len(q))
	}
}

// TestCircuitBreakerDisabledUnchanged 未挂接=零熔断：连败不熔断不抑制（基线保护）。
func TestCircuitBreakerDisabledUnchanged(t *testing.T) {
	r := NewRunLog(&RunOptions{RingSize: 64})
	for i := 0; i < 5; i++ {
		circuitFailRun(t, r, int64(i+1))
	}
	if out := r.StartRunOutcome(circuitTimerRec(30), ExecutorBinding{}); !out.Accepted {
		t.Fatal("闸未挂接时 timer 拍应照常受理")
	}
	r.mu.Lock()
	_, has := r.circuit["circ-wf"]
	r.mu.Unlock()
	if has {
		t.Fatal("闸未挂接不应建熔断账")
	}
}
