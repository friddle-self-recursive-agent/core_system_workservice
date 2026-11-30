// inner127_test.go —— issue #127 修复验收：inner-agent 派发容量闸（复用 fanout 旋钮）、
// 无回执超时指数退避重派一次再失败终态（重派留痕）、失败分类取证（inner 无回执）。
package workflow

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// inner127Spec 单节点表（Idle→Analyzing，Analyzing=executor=inner；StartRun 推进到该相位后
// 由 Advance 的 inner 停留门挂起+派发——与 w5svc 超时闸同构）。
var inner127Spec = SpecView{
	Phases: []string{"Idle", "Analyzing"},
	Transitions: []TransitionRow{
		{From: "Idle", On: EdgeAdvance, To: "Analyzing"},
	},
	Nodes: []NodeView{
		{Name: "batch-judge", Phase: "Analyzing", Unit: "agent", Op: "judge-issues-batch", Executor: "inner"},
	},
}

func inner127Rec(dedup string) TriggerRecord {
	return TriggerRecord{
		Seq: 1, EventID: dedup, Type: "ReconcileTick", DedupKey: dedup,
		At: time.Now(), ReceivedAt: time.Now(), Route: "workflows/inner127",
		Involved: "Task/global/inner127",
	}
}

func inner127Runs(agent InnerAgentRunner, backoff time.Duration) *RunLog {
	return NewRunLog(&RunOptions{
		Specs:             SpecFunc(func(string) SpecView { return inner127Spec }),
		InnerAgent:        agent,
		InnerRetryBackoff: backoff,
	})
}

// inner127Agent 模拟 LLM 出口无回执（返回 error=不触发 InnerDone 续行）。
// hold 非 nil 时占住调用直到测试放行（并发闸验在飞数用）；否则短睡制造重叠。
type inner127Agent struct {
	hold        chan struct{}
	mu          sync.Mutex
	calls       int
	inFlight    int
	maxInFlight int
}

func (a *inner127Agent) RunInner(RunRecord, NodeView) (string, error) {
	a.mu.Lock()
	a.calls++
	a.inFlight++
	if a.inFlight > a.maxInFlight {
		a.maxInFlight = a.inFlight
	}
	a.mu.Unlock()
	if a.hold != nil {
		select {
		case <-a.hold:
		case <-time.After(3 * time.Second):
		}
	} else {
		time.Sleep(30 * time.Millisecond)
	}
	a.mu.Lock()
	a.inFlight--
	a.mu.Unlock()
	return "", errors.New("inner 无回执（测试桩）")
}

func (a *inner127Agent) stats() (calls, maxInFlight int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls, a.maxInFlight
}

func inner127WaitCalls(t *testing.T, a *inner127Agent, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if calls, _ := a.stats(); calls >= want {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	calls, _ := a.stats()
	t.Fatalf("等待 RunInner 调用超时：want=%d got=%d", want, calls)
}

func inner127AgeAnchor(t *testing.T, runs *RunLog, idx int, age time.Duration) {
	t.Helper()
	runs.mu.Lock()
	defer runs.mu.Unlock()
	run := &runs.ring[idx]
	for i := len(run.History) - 1; i >= 0; i-- {
		if run.History[i].On == EdgeInnerSpawn || run.History[i].On == EdgeInnerRetry {
			run.History[i].At = stampNano(time.Now().Add(-age))
			return
		}
	}
	t.Fatalf("run 未找到 inner 起跑锚：%+v", run.History)
}

func inner127CountRow(r RunRecord, on string) int {
	n := 0
	for _, h := range r.History {
		if h.On == on {
			n++
		}
	}
	return n
}

func TestInner127RetryBackoffExponential(t *testing.T) {
	if got := innerRetryBackoff(0); got != 2*time.Second {
		t.Fatalf("attempt0 退避应 2s，得 %s", got)
	}
	if got := innerRetryBackoff(1); got != 4*time.Second {
		t.Fatalf("attempt1 退避应 4s（指数），得 %s", got)
	}
	if got := innerRetryBackoff(2); got != 8*time.Second {
		t.Fatalf("attempt2 退避应 8s，得 %s", got)
	}
	if got := innerRetryBackoff(99); got != innerRetryBackoffMax {
		t.Fatalf("退避应封顶 %s，得 %s", innerRetryBackoffMax, got)
	}
	if innerMaxRetries != 1 {
		t.Fatalf("无回执重派次数应 1，得 %d", innerMaxRetries)
	}
}

// TestInner127DispatchGateBounded --fanout-concurrency 复用为 inner LLM 派发上限：
// 6 条同拍子链 inner 调用在飞不超过 2，且全部执行（超额排队不丢）。
func TestInner127DispatchGateBounded(t *testing.T) {
	prev := CurrentIssueScan()
	if err := ConfigureIssueScan(IssueScanOptions{PerPage: prev.PerPage, FanoutMaxConcurrent: 2}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ConfigureIssueScan(prev) })
	if got := InnerDispatchGate().Limit(); got != 2 {
		t.Fatalf("inner 派发闸应复用 fanout 并发上限 2，得 %d", got)
	}

	agent := &inner127Agent{}
	runs := inner127Runs(agent, 0)
	for i := 0; i < 6; i++ {
		runs.StartRun(inner127Rec("inner127-gate-"+strconv.Itoa(i)), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/inner127"})
		runs.Advance() // 落 inner 节点挂起+派发 RunInner
	}
	inner127WaitCalls(t, agent, 6)
	calls, maxInFlight := agent.stats()
	if calls != 6 || maxInFlight > 2 || maxInFlight < 2 {
		t.Fatalf("并发闸未生效：calls=%d maxInFlight=%d（欲 6 / 2）", calls, maxInFlight)
	}
}

// TestInner127NoReplyRetryThenFail 主链路：未超时零边→超时重派一次（inner-retry 留痕+
// State 计数）→再挂失败终态（inner-timeout，父 join 按失败计）→幂等不再动作。
func TestInner127NoReplyRetryThenFail(t *testing.T) {
	prev := CurrentIssueScan()
	t.Cleanup(func() { _ = ConfigureIssueScan(prev) })

	hold := make(chan struct{})
	agent := &inner127Agent{hold: hold}
	t.Cleanup(func() { close(hold) })
	runs := inner127Runs(agent, time.Millisecond)
	runs.StartRun(inner127Rec("inner127-retry"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/inner127"})
	runs.Advance() // 落 inner 节点挂起+首次派发
	first := runAt(runs, 0)
	if first.Status != RunSuspended || first.SuspendWhy != SuspendInner {
		t.Fatalf("入口 inner 节点应挂起，得 %s/%s", first.Status, first.SuspendWhy)
	}
	inner127WaitCalls(t, agent, 1)

	// 未超时零边。
	inner127AgeAnchor(t, runs, 0, time.Minute)
	runs.Advance()
	last := runAt(runs, 0)
	if last.Status != RunSuspended || inner127CountRow(last, EdgeInnerRetry) != 0 {
		t.Fatalf("未超时应保持挂起且无重派行，得 %s rows=%+v", last.Status, last.History)
	}

	// 超阈值 → inner-retry（重派留痕、重新计时、仍在飞计数）。
	inner127AgeAnchor(t, runs, 0, innerSuspendTimeout+time.Minute)
	runs.Advance()
	last = runAt(runs, 0)
	if last.Status != RunSuspended || last.SuspendWhy != SuspendInner {
		t.Fatalf("重派后应保持 inner 挂起，得 %s/%s", last.Status, last.SuspendWhy)
	}
	if h, ok := w5svcHistRow(last, EdgeInnerRetry); !ok || !strings.Contains(h.Note, "重派") {
		t.Fatalf("超时应落 inner-retry 行（Note=重派因由），得 %+v", h)
	}
	if got := runs.State().InnerRetried; got != 1 {
		t.Fatalf("InnerRetried 应 1，得 %d", got)
	}
	inner127WaitCalls(t, agent, 2) // 重派真再派发一次 RunInner

	// 重派仍无回执超阈值 → inner-timeout 失败终态。
	inner127AgeAnchor(t, runs, 0, innerSuspendTimeout+time.Minute)
	runs.Advance()
	last = runAt(runs, 0)
	if last.Status != RunFailed {
		t.Fatalf("重派后仍无回执应失败终态，得 %s/%s", last.Status, last.SuspendWhy)
	}
	if h, ok := w5svcHistRow(last, EdgeInnerTimeout); !ok || !strings.Contains(h.Note, "无回执") {
		t.Fatalf("终态应落 inner-timeout 行（Note=无回执），得 %+v", h)
	}
	if got := runs.State().InnerTimedOut; got != 1 {
		t.Fatalf("InnerTimedOut 应 1，得 %d", got)
	}
	if !innerNoReply(last.History) {
		t.Fatal("inner-timeout 行应被失败分类取证识别")
	}

	// 幂等：终态后不再加行不再计数不再派发。
	runs.Advance()
	runs.Advance()
	last = runAt(runs, 0)
	if inner127CountRow(last, EdgeInnerTimeout) != 1 || inner127CountRow(last, EdgeInnerRetry) != 1 {
		t.Fatalf("终态后轨迹应零动作：timeout=%d retry=%d", inner127CountRow(last, EdgeInnerTimeout), inner127CountRow(last, EdgeInnerRetry))
	}
	if calls, _ := agent.stats(); calls != 2 || runs.State().InnerTimedOut != 1 {
		t.Fatalf("终态后不应再派发/计数：calls=%d timedOut=%d", calls, runs.State().InnerTimedOut)
	}
}

// TestInner127ZeroFlipNoInnerAgent InnerAgent 缺席=零翻转（闸/重派不作用）。
func TestInner127ZeroFlipNoInnerAgent(t *testing.T) {
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return inner127Spec })})
	runs.StartRun(inner127Rec("inner127-nil"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/inner127"})
	runs.Advance()
	if got := runs.State().InnerTimedOut; got != 0 {
		t.Fatalf("InnerAgent 缺席不应计 inner 超时，得 %d", got)
	}
	if inner127CountRow(runAt(runs, 0), EdgeInnerSpawn) != 0 {
		t.Fatal("InnerAgent 缺席不应落 inner-spawn 行（零翻转）")
	}
}
