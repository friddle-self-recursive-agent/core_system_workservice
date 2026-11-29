// retry42_rollback_test.go —— #42 rollback 四类分派：never/auto[code|agent|human]/ask/
// optional+irreversible 走既有通路（connectops/inner/人审升级/直修），节点级优先 + by-step 兜底。
package workflow

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// retry42RollbackProbe 直接驱动 rollbackForLocked（锁内纯判定），返回派发请求与轨迹行。
func retry42RollbackProbe(t *testing.T, runs *RunLog, rb RollbackView, nodeRB RollbackView, policy string) (*spawnReq, HistoryRow) {
	t.Helper()
	retry42Seed(t, runs, retry42Verification(2), OnFailedView{RollbackPolicy: policy}, OnEscalateView{Action: "pause"}, rb)
	runs.mu.Lock()
	r := &runs.ring[len(runs.ring)-1]
	node := NodeView{Name: "verify", Phase: "Verifying", Unit: "service", Connector: "connectops-developer", Op: "acceptance"}
	if nodeRB.Declared() {
		node.Rollback = nodeRB
	}
	r.Nodes = []NodeView{node}
	sp := runs.rollbackForLocked(r, "单元测试失败")
	hist := r.History[len(r.History)-1]
	runs.mu.Unlock()
	return sp, hist
}

// TestRetry42RollbackNeverAndIrreversible never / optional+irreversible：不回滚、无派发，
// 轨迹含直修/无逆操作说明（事前人审事后补救，不做逆操作）。
func TestRetry42RollbackNeverAndIrreversible(t *testing.T) {
	cases := []RollbackView{
		{Policy: RollbackNever, Description: "直修"},
		{Policy: RollbackOptional, Type: RollbackIrreversible, Description: "无逆操作"},
	}
	for _, rb := range cases {
		runs := NewRunLog(nil)
		sp, hist := retry42RollbackProbe(t, runs, rb, RollbackView{}, "")
		if sp != nil {
			t.Fatalf("%s 不应派发逆操作: %+v", rb.Policy, sp)
		}
		if !strings.Contains(hist.On, "rollback-none") || !strings.Contains(hist.Note, rb.Description) {
			t.Fatalf("应留直修轨迹+描述: %+v", hist)
		}
	}
}

// TestRetry42RollbackAutoCode auto+code：既有 connectops 通路派发 inverseOp（缺省 rollback），
// connector 取失败节点声明，description/docRef 随参数进执行面。
func TestRetry42RollbackAutoCode(t *testing.T) {
	runs := NewRunLog(nil)
	rb := RollbackView{Policy: RollbackAuto, Type: RollbackCode, InverseOp: "build-undo", Description: "确定性回退", DocRef: "doc/undo"}
	sp, hist := retry42RollbackProbe(t, runs, rb, RollbackView{}, "")
	if sp == nil || sp.kind != spawnKindOps {
		t.Fatalf("auto+code 应走 connectops 通路: %+v", sp)
	}
	if sp.node.Op != "build-undo" || sp.node.Connector != "connectops-developer" || sp.node.Unit != "connectops" {
		t.Fatalf("逆 op/connector 应随节点声明: %+v", sp.node)
	}
	if sp.node.Params["docRef"] != "doc/undo" || sp.node.Params["description"] != "确定性回退" {
		t.Fatalf("回滚文档应进执行参数: %+v", sp.node.Params)
	}
	if !strings.Contains(hist.Note, "doc/undo") {
		t.Fatalf("轨迹应带 docRef 供回查: %+v", hist)
	}
	// 缺省 inverseOp=rollback。
	runs2 := NewRunLog(nil)
	sp2, _ := retry42RollbackProbe(t, runs2, RollbackView{Policy: RollbackAuto, Type: RollbackCode}, RollbackView{}, "")
	if sp2 == nil || sp2.node.Op != "rollback" {
		t.Fatalf("未声明 inverseOp 应缺省 rollback: %+v", sp2)
	}
}

// TestRetry42RollbackAutoAgent auto+agent：既有 inner agent 通路读 description/docRef 诊断回滚。
func TestRetry42RollbackAutoAgent(t *testing.T) {
	runs := NewRunLog(nil)
	rb := RollbackView{Policy: RollbackAuto, Type: RollbackAgent, Description: "读回滚文档诊断"}
	sp, hist := retry42RollbackProbe(t, runs, rb, RollbackView{}, "")
	if sp == nil || sp.kind != spawnKindInner || sp.node.Executor != "inner" || sp.node.Unit != "agent" {
		t.Fatalf("auto+agent 应走 inner 通路: %+v", sp)
	}
	if sp.node.Params["description"] != "读回滚文档诊断" || !strings.Contains(hist.On, "rollback-inner") {
		t.Fatalf("描述应随参数+轨迹: %+v / %+v", sp.node.Params, hist)
	}
}

// TestRetry42RollbackHumanAndAsk auto+human / ask：无自动逆操作派发，留人审轨迹（由
// onEscalate 的通知/暂停承载，走既有审批升级通路）。
func TestRetry42RollbackHumanAndAsk(t *testing.T) {
	for _, rb := range []RollbackView{
		{Policy: RollbackAuto, Type: RollbackHuman, Description: "按 Runbook 回滚"},
		{Policy: RollbackAsk, Description: "问人是否回滚"},
	} {
		runs := NewRunLog(nil)
		sp, hist := retry42RollbackProbe(t, runs, rb, RollbackView{}, "")
		if sp != nil {
			t.Fatalf("%s 不应自动派发逆操作: %+v", rb.Policy, sp)
		}
		if !strings.Contains(hist.On, "rollback-approval") && !strings.Contains(hist.On, "rollback-ask") {
			t.Fatalf("应留人审/问人轨迹: %+v", hist)
		}
		if !strings.Contains(hist.Note, rb.Description) {
			t.Fatalf("轨迹应带回滚描述供人诊断: %+v", hist)
		}
	}
}

// TestRetry42RollbackNodePriorityAndByStep 节点级 rollback 优先于 workflow 级；by-step
// 未声明节点细则时回落 onFailed.rollbackPolicy（#42 走既有声明通路，不即兴）。
func TestRetry42RollbackNodePriorityAndByStep(t *testing.T) {
	// 节点级 auto+code 覆盖 workflow 级 ask。
	runs := NewRunLog(nil)
	sp, hist := retry42RollbackProbe(t, runs,
		RollbackView{Policy: RollbackAsk},
		RollbackView{Policy: RollbackAuto, Type: RollbackCode, InverseOp: "node-undo"}, "")
	if sp == nil || sp.kind != spawnKindOps || sp.node.Op != "node-undo" || !strings.Contains(hist.On, "rollback-ops") {
		t.Fatalf("节点级应优先: %+v / %+v", sp, hist)
	}
	// by-step 无节点细则 → onFailed.rollbackPolicy=never（不回滚直修）。
	runs2 := NewRunLog(nil)
	sp2, hist2 := retry42RollbackProbe(t, runs2,
		RollbackView{Policy: RollbackByStep}, RollbackView{}, RollbackNever)
	if sp2 != nil || !strings.Contains(hist2.On, "rollback-none") {
		t.Fatalf("by-step 应回落 onFailed 策略: %+v / %+v", sp2, hist2)
	}
}

// retry42OpsStub 记录 connectops 派发的假体（验证四类分派真走既有执行通路）。
type retry42OpsStub struct {
	mu    sync.Mutex
	calls []NodeView
}

func (s *retry42OpsStub) RunOp(run RunRecord, node NodeView) {
	s.mu.Lock()
	s.calls = append(s.calls, node)
	s.mu.Unlock()
}

func (s *retry42OpsStub) snapshot() []NodeView {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]NodeView, len(s.calls))
	copy(out, s.calls)
	return out
}

// TestRetry42RollbackDispatchIntegration 升级耗尽时 auto+code 回滚真派发到 ConnectOpsRunner
// （既有通路，不是新执行面）——异步 goroutine 用轮询等待（不 sleep 无界）。
func TestRetry42RollbackDispatchIntegration(t *testing.T) {
	runs := NewRunLog(nil)
	stub := &retry42OpsStub{}
	runs.opts.ConnectOpsRunner = stub
	retry42Seed(t, runs, VerificationView{Mode: "both", OnFail: "block",
		Conditions: []VerifyConditionView{{ID: "lint", Command: "audit", Required: true}}},
		OnFailedView{MaxAttempts: 1}, OnEscalateView{Action: "pause"},
		RollbackView{Policy: RollbackAuto, Type: RollbackCode, InverseOp: "undo-it"})
	runs.opts.VerifyGate = retry42BlockGate()
	runs.Advance() // 计数 1
	runs.Advance() // 耗尽：回滚派发 + 升级暂停
	deadline := 200
	for i := 0; i < deadline && len(stub.snapshot()) == 0; i++ {
		// 让出调度：短 sleep 仅用于等异步 goroutine，有界。
		time.Sleep(time.Millisecond)
	}
	got := stub.snapshot()
	if len(got) != 1 || got[0].Op != "undo-it" {
		t.Fatalf("auto+code 应真派发一次 connectops 逆 op: %+v", got)
	}
	if Phase(runAt(runs, 0).Phase) != Paused {
		t.Fatalf("升级仍应暂停: %+v", runAt(runs, 0))
	}
}
