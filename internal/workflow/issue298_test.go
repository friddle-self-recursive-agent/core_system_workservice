// issue298_test.go —— issue #298 修复验收：inner 无回执超时闸的重派必须真实产生新执行，
// 不被「同 requestId 在途共享」去重吞掉（#294-5 InnerDoneKeyed/在途共享回归——run 27222
// inner-spawn 后 30min+ 零 inner-retry/inner-timeout 实证）。
//
// 键语义：首派=base 键（InnerRequestID）；超时重派=新生代键 base#r<gen>。共享表项只合并
// 同 requestId 的并发在途调用；旧代键在超时重派后失效（Runner.SetInnerRequestKey 注销 +
// InnerDoneKeyed 键比对丢弃旧代迟到回执）。
package workflow

import (
	"errors"
	"sync"
	"testing"
	"time"
)

// keyedSharingAgent 模拟 #294-5 形实现侧执行核（同键在途共享）：
// 同 key 派发在首个执行在途时共享其结果（等待，不再执行）；键不同=真实新执行。
// 首派可被测试钉死在途（黑洞），验证超时重派（新生代键）不被共享吞。
type keyedSharingAgent struct {
	mu       sync.Mutex
	flights  map[string]chan struct{} // key → 在途执行（完成即关）
	keys     []string                 // RunInner 实收派发键序（派发真实性的取证锚）
	execs    int                      // 真实执行数（共享等待不计）
	blackHoe string                  // 钉死在途的键（空=无黑洞）
}

func newKeyedSharingAgent() *keyedSharingAgent {
	return &keyedSharingAgent{flights: map[string]chan struct{}{}}
}

// exec 执行核：同键在途=共享等待（不真实执行）；无在途=注册并真实执行（黑洞键永不收尾）。
func (a *keyedSharingAgent) exec(key string) (string, error) {
	a.mu.Lock()
	if _, ok := a.flights[key]; ok {
		ch := a.flights[key]
		a.mu.Unlock()
		<-ch // 同 requestId 并发在途=共享结果（#294-5 语义——只合并并发调用）
		return "", errors.New("共享等待被放行（原执行无回执）")
	}
	ch := make(chan struct{})
	a.flights[key] = ch
	a.keys = append(a.keys, key)
	a.execs++
	hole := key == a.blackHoe
	a.mu.Unlock()
	if hole {
		<-ch // 黑洞：该键的执行永不收尾（模拟 LLM 无 deadline 网关黑洞）
		return "", errors.New("黑洞执行被测试放行")
	}
	a.mu.Lock()
	delete(a.flights, key)
	close(ch)
	a.mu.Unlock()
	return "", errors.New("inner 无回执（测试桩——不触发续行）")
}

// keyPassAgent 引擎派发面：SetInnerRequestKey 移交的键随下一发 RunInner 透传给执行核
// （与 approvaldiff Runner 的 innerKeyOf 移交语义同形；键缺席=派生兜底）。
type keyPassAgent struct {
	inner *keyedSharingAgent
	mu    sync.Mutex
	next  string
}

func (k *keyPassAgent) SetInnerRequestKey(_ RunRecord, _ NodeView, key string) {
	k.mu.Lock()
	k.next = key
	k.mu.Unlock()
}

func (k *keyPassAgent) RunInner(run RunRecord, node NodeView) (string, error) {
	k.mu.Lock()
	key := k.next
	if key == "" {
		key = InnerRequestID(run, node) // 引擎缺席=派生兜底（Runner.innerKeyOf 同式）
	}
	k.next = ""
	k.mu.Unlock()
	return k.inner.exec(key)
}

// waitKeyPassCalls 轮询等待执行核累计到 want 次真实执行（派发面异步 goroutine）。
func waitKeyPassCalls(t *testing.T, agent *keyedSharingAgent, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		agent.mu.Lock()
		n := len(agent.keys)
		agent.mu.Unlock()
		if n >= want {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	agent.mu.Lock()
	defer agent.mu.Unlock()
	t.Fatalf("等待真实执行超时：want=%d got=%d keys=%v", want, len(agent.keys), agent.keys)
}

// Test298TimeoutRedispatchRealExecution 主链路（缩阈值=历史锚回拨，inner127 同法）：
// inner-spawn 无回执超限 → inner-retry 落行（Evidence=新生代键）→ 重派真实执行（不被
// 首派黑洞在途共享吞——实收键=新生代键、真实执行数=2）→ 再挂 → inner-timeout 失败终态。
func Test298TimeoutRedispatchRealExecution(t *testing.T) {
	agent := newKeyedSharingAgent()
	pass := &keyPassAgent{inner: agent}
	runs := inner127Runs(pass, time.Millisecond) // 退避缩到最小——重派立即派发

	runs.StartRun(inner127Rec("298-main"), ExecutorBinding{})
	runs.Advance() // 落 inner 节点挂起+首次派发
	waitKeyPassCalls(t, agent, 1) // 首派落

	// 首派钉死黑洞在途（真实键=base——经执行核留痕读出）。
	agent.mu.Lock()
	base := ""
	if len(agent.keys) > 0 {
		base = agent.keys[0]
	}
	agent.blackHoe = base
	agent.mu.Unlock()
	if base == "" {
		t.Fatalf("首派键缺席（Evidence 留痕断）：%v", agent.keys)
	}
	runs.mu.Lock()
	run0 := runs.ring[0]
	runs.mu.Unlock()
	if want := InnerRequestID(run0, inner127Spec.Nodes[0]); base != want {
		t.Fatalf("首派键应=InnerRequestID base 键，得 %s want %s", base, want)
	}

	// 超限 → inner-retry（重派新生代键——真实执行不被首派黑洞共享吞）。
	inner127AgeAnchor(t, runs, 0, innerSuspendTimeout+time.Minute)
	runs.Advance() // 超限拍：落 inner-retry 行 + 锁外重派（迁移计数不含挂起闸动作）
	waitKeyPassCalls(t, agent, 2) // 重派真实派发（同键在途共享不吞超时重派）
	agent.mu.Lock()
	keys := append([]string{}, agent.keys...)
	execs := agent.execs
	agent.mu.Unlock()
	if len(keys) < 2 {
		t.Fatalf("应有两个派发键（首派+重派），得 %v", keys)
	}
	retryKey := keys[len(keys)-1]
	if want := innerRetryKey(base, 1); retryKey != want {
		t.Fatalf("重派键应=新生代键 %s，得 %s", want, retryKey)
	}
	if execs < 2 {
		t.Fatalf("重派应真实执行（非共享等待），真实执行数=%d", execs)
	}

	// inner-retry 行 Evidence 与重派实收键同源（账面↔派发键零漂移）。
	runs.mu.Lock()
	var retryRow *HistoryRow
	for i := range runs.ring[0].History {
		if runs.ring[0].History[i].On == EdgeInnerRetry {
			h := runs.ring[0].History[i]
			retryRow = &h
		}
	}
	runs.mu.Unlock()
	if retryRow == nil {
		t.Fatal("超限拍应落 inner-retry 行")
	}
	if retryRow.Evidence != retryKey {
		t.Fatalf("inner-retry 行 Evidence %s 应与重派实收键 %s 同源", retryRow.Evidence, retryKey)
	}

	// 再挂 → inner-timeout 失败终态（重派后仍无回执，闸按失败如实收口）。
	inner127AgeAnchor(t, runs, 0, innerSuspendTimeout+time.Minute)
	runs.Advance() // 再挂拍：inner-timeout 失败终态
	runs.mu.Lock()
	defer runs.mu.Unlock()
	run := runs.ring[0]
	if run.Status != RunFailed {
		t.Fatalf("重派仍无回执应失败终态，得 %s", run.Status)
	}
	last := run.History[len(run.History)-1]
	if last.On != EdgeInnerTimeout {
		t.Fatalf("终态应落 inner-timeout 行，得 %+v", last)
	}
	if innerRetryCount(run.History) != 1 {
		t.Fatalf("重派留痕应恰 1 条，得 %d", innerRetryCount(run.History))
	}
}

// Test298StaleGenerationReceiptDiscarded 旧代（首派）黑洞执行迟到回执不得接管重派后的
// 执行窗口：InnerDoneKeyed 以末条起跑行 Evidence（新生代键）比对——键不符=幂等 noop；
// 新生代键回执照常接管。
func Test298StaleGenerationReceiptDiscarded(t *testing.T) {
	runs := inner127Runs(nil, 0) // InnerAgent nil——只造账不走派发
	id := int64(9001)
	runs.mu.Lock()
	node := inner127Spec.Nodes[0]
	base := InnerRequestID(RunRecord{Run: id}, node)
	gen1 := innerRetryKey(base, 1)
	runs.ring = append(runs.ring, RunRecord{
		Run: id, Workflow: "w", Phase: "Analyzing", Status: RunSuspended, SuspendWhy: SuspendInner,
		History: []HistoryRow{
			{On: EdgeInnerSpawn, At: stampNano(time.Now().Add(-30 * time.Minute)), Evidence: base},
			{On: EdgeInnerRetry, At: stampNano(time.Now().Add(-1 * time.Minute)), Evidence: gen1},
		},
	})
	runs.mu.Unlock()
	if runs.InnerDoneKeyed(id, base, "inner:batch-judge", "decision:proceed") {
		t.Fatal("旧代键迟到回执应被丢弃（键不符 noop）")
	}
	if !runs.InnerDoneKeyed(id, gen1, "inner:batch-judge", "decision:proceed") {
		t.Fatal("新生代键回执应接管续行")
	}
	runs.mu.Lock()
	defer runs.mu.Unlock()
	if runs.ring[0].Status != RunRunning {
		t.Fatalf("新生代回执后应续行 running，得 %s", runs.ring[0].Status)
	}
}

// Test298RetryKeyShape 世代键词形：首派=base 无后缀；重派=base#r<gen>，gen 递增。
func Test298RetryKeyShape(t *testing.T) {
	base := "inner:42:batch-judge"
	if innerRetryKey(base, 1) != base+"#r1" || innerRetryKey(base, 2) != base+"#r2" {
		t.Fatalf("世代键词形断：%s", innerRetryKey(base, 1))
	}
}
