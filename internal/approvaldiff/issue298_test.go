// issue298_test.go —— issue #298 修复验收（approvaldiff Runner 侧）：「同 requestId 在途
// 共享」只合并同 requestId 的并发在途调用；键超时重派（引擎移交新生代键）后旧代在途
// 共享表项立即失效——重派不被共享吞、真实执行。
package approvaldiff

import (
	"sync"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// Test298FlightConcurrentShareStillMerges 同键并发在途=共享同一执行（#294-5 语义保留）。
func Test298FlightConcurrentShareStillMerges(t *testing.T) {
	r := &Runner{}
	run := workflow.RunRecord{Run: 42}
	node := workflow.NodeView{Name: "batch-judge"}
	r.SetInnerRequestKey(run, node, "inner:42:batch-judge")

	f1, joined1 := r.flightJoin("inner:42:batch-judge")
	if joined1 {
		t.Fatal("首派应注册在途执行（非共享）")
	}
	var wg sync.WaitGroup
	joinedSeen := make(chan *innerFlight, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		f2, joined := r.flightJoin("inner:42:batch-judge")
		if !joined {
			t.Error("同键并发派发应命中在途共享")
		}
		joinedSeen <- f2
	}()
	f2 := <-joinedSeen
	if f2 != f1 {
		t.Fatal("同键并发派发应共享同一 flight")
	}
	r.flightFinish("inner:42:batch-judge", f1, "decision:proceed", nil)
	wg.Wait()
}

// Test298FlightSupersededKeyInvalidates 键超时重派（新生代键移交）后，旧代键在途共享
// 表项失效：同旧键再派发=重新注册新执行（不命中旧共享面——run 27222 黑洞首派不被
// 复用），旧 flight 收尾照常（flights[key]==f 判保护注销后的迟到收尾零副作用）。
func Test298FlightSupersededKeyInvalidates(t *testing.T) {
	r := &Runner{}
	run := workflow.RunRecord{Run: 42}
	node := workflow.NodeView{Name: "batch-judge"}
	base := "inner:42:batch-judge"
	gen1 := "inner:42:batch-judge#r1"

	r.SetInnerRequestKey(run, node, base)
	fOld, joined := r.flightJoin(base)
	if joined {
		t.Fatal("首派应注册在途执行")
	}

	// 引擎超时重派：移交新生代键 → 旧代键在途共享表项立即失效。
	r.SetInnerRequestKey(run, node, gen1)
	r.flightMu.Lock()
	_, stillListed := r.flights[base]
	r.flightMu.Unlock()
	if stillListed {
		t.Fatal("旧代键在途表项应已从共享面注销")
	}
	if _, hit := r.flightJoin(base); hit {
		t.Fatal("旧代键失效后再派发不得命中旧共享面（#298——重派不被共享吞）")
	}

	// 新生代键独立注册；旧 flight 迟到收尾零副作用（不误删新生代表项）。
	fNew, joined := r.flightJoin(gen1)
	if joined {
		t.Fatal("新生代键应注册新执行")
	}
	r.flightFinish(base, fOld, "", nil) // 旧代黑洞执行迟到收尾
	r.flightMu.Lock()
	cur, ok := r.flights[gen1]
	r.flightMu.Unlock()
	if !ok || cur != fNew {
		t.Fatal("旧代迟到收尾不得影响新生代在途表项")
	}
	r.flightFinish(gen1, fNew, "decision:proceed", nil)
}
