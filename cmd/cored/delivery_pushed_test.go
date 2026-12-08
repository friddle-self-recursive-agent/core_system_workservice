// delivery_pushed_test.go —— issue #367 cmd/cored 锚测：交付落地即拍装配桥
//（push→merge→close 同拍收口的事件半边）。
//
// 锚四条：①父 run fanout 挂起时 join 催拍命中（DeliveryJoinNudge 续行——落地即拍不等
// 下一拍）；②join 判据不满足/父已续行=零作用（幂等零翻转）；③RunBatchDone 事件发布
// （dedup=delivery-pushed:<run>——分析链/事件流即时可见）；④桥缺席=诚实不派发不发布。
package main

import (
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// Test367DeliveryPushedHookNudgesJoin 父 run 挂 fanout join → 催拍续行（落地即拍）。
func Test367DeliveryPushedHookNudgesJoin(t *testing.T) {
	runs := workflow.NewRunLog(nil)
	parent := seed367HookRun(t, runs, workflow.SubRunSpawned)
	// 子 run 现势已终态但父行未回填（信号丢失窗口——催拍应治愈）。
	mutateSubStatus367(runs, parent, workflow.SubRunConverged)

	bridge := &opsRunBridge{runs: runs}
	hook := deliveryPushedHook(nil, nil, &bridge, func(string, ...any) {})
	hook(workflow.RunRecord{Run: parent, Workflow: "core-system-developer-loop", Involved: "Workflow/global/x"})
	run, _ := runs.RunOf(parent)
	if run.Status == workflow.RunSuspended || run.SuspendWhy == workflow.SuspendFanout {
		t.Fatalf("催拍后父 run 应已续行，得 status=%s why=%s", run.Status, run.SuspendWhy)
	}
}

// Test367DeliveryPushedHookNoopWhenJoined 父 run 已续行/子 run 在途=零作用（幂等）。
func Test367DeliveryPushedHookNoopWhenJoined(t *testing.T) {
	runs := workflow.NewRunLog(nil)
	parent := seed367HookRun(t, runs, workflow.SubRunSpawned) // 子行在途
	bridge := &opsRunBridge{runs: runs}
	hook := deliveryPushedHook(nil, nil, &bridge, func(string, ...any) {})
	hook(workflow.RunRecord{Run: parent, Workflow: "core-system-developer-loop"})
	run, _ := runs.RunOf(parent)
	if run.Status != workflow.RunSuspended || run.SuspendWhy != workflow.SuspendFanout {
		t.Fatalf("join 判据不满足=父 run 应保持 fanout 挂起，得 status=%s why=%s", run.Status, run.SuspendWhy)
	}
}

// Test367DeliveryPushedHookPublishesEvent 事件发布（RunBatchDone 词形 + dedup 尾段 run 号）。
func Test367DeliveryPushedHookPublishesEvent(t *testing.T) {
	bus := eventbus.NewBus(&eventbus.Options{DedupWindow: time.Millisecond})
	ch, cancel := bus.Subscribe("")
	defer cancel()
	sch, err := scheme.LoadFile("../../internal/setup/default_scheme.yaml")
	if err != nil {
		// scheme 缺席=事件路显式不发布（runbatch_done.go 同口径——诚实缺口非故障）
		t.Skipf("scheme.yaml 载入缺席（事件路诚实降级）: %v", err)
	}
	runs := workflow.NewRunLog(nil)
	parent := seed367HookRun(t, runs, workflow.SubRunConverged)
	bridge := &opsRunBridge{runs: runs}
	hook := deliveryPushedHook(bus, sch, &bridge, func(string, ...any) {})
	hook(workflow.RunRecord{Run: parent, Workflow: "core-system-developer-loop", Owner: "global",
		Involved: "Workflow/global/core-system-developer-loop"})
	select {
	case ev := <-ch:
		if ev.Type != "RunBatchDone" {
			t.Fatalf("应发布 RunBatchDone（交付完成即时可见），得 %s", ev.Type)
		}
		if ev.DedupKey != "delivery-pushed:"+itoa367Core(parent) {
			t.Fatalf("dedup 应为 delivery-pushed:<run>，得 %q", ev.DedupKey)
		}
	case <-time.After(time.Second):
		t.Fatal("交付落地应发布事件（未收到）")
	}
}

// Test367DeliveryPushedHookNilBridge 桥缺席=诚实不派发（零作用零 panic）。
func Test367DeliveryPushedHookNilBridge(t *testing.T) {
	var bridge *opsRunBridge
	hook := deliveryPushedHook(nil, nil, &bridge, func(string, ...any) {})
	hook(workflow.RunRecord{Run: 1}) // 桥 nil=零作用（不派发不发布）
}

// seed367HookRun 父 run（fanout 挂起）+ 一条子 run（指定终态）。
func seed367HookRun(t *testing.T, runs *workflow.RunLog, childStatus string) int64 {
	t.Helper()
	out := runs.StartRunOutcome(workflow.TriggerRecord{Seq: 1, Type: "TimerTick", Route: "workflows/core-system-developer-loop",
		Involved: "Workflow/global/core-system-developer-loop", ReceivedAt: time.Now()},
		workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/core-system-developer-loop"})
	if !out.Accepted {
		t.Fatalf("父 run 受理失败: %+v", out)
	}
	parent := out.RunID
	outC := runs.StartRunOutcome(workflow.TriggerRecord{Seq: 2, Type: "sub:plan-item", Route: "workflows/core-system-developer-loop",
		Involved: "Repository/global/core_system_workservice#367", ParentRun: parent,
		DedupKey: "fanout:" + itoa367Core(parent) + ":367", ReceivedAt: time.Now()},
		workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "workflows/core-system-developer-loop"})
	if !outC.Accepted {
		t.Fatalf("子 run 受理失败: %+v", outC)
	}
	runs.AttachSubRuns(parent, []workflow.SubRunRef{{Run: outC.RunID, ItemKey: "367", Status: childStatus}})
	mutateParentFanout367(runs, parent)
	if childStatus == workflow.SubRunConverged || childStatus == workflow.SubRunFailed {
		runs.FanoutSignal(parent, outC.RunID, childStatus)
	}
	return parent
}

// mutateSubStatus367 直改父 run.SubRuns 状态词（fanout 挂起态的 join 判据输入——测试投影面）。
func mutateSubStatus367(runs *workflow.RunLog, parent int64, status string) {
	runs.MutateForTest(parent, func(run *workflow.RunRecord) {
		for i := range run.SubRuns {
			run.SubRuns[i].Status = status
		}
	})
}

// mutateParentFanout367 父 run 挂到 fanout join 窗口（SuspendFanout——与引擎落点同词形）。
func mutateParentFanout367(runs *workflow.RunLog, parent int64) {
	runs.MutateForTest(parent, func(run *workflow.RunRecord) {
		run.Status = workflow.RunSuspended
		run.SuspendWhy = workflow.SuspendFanout
		run.Phase = "Executing"
	})
}

func itoa367Core(n int64) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
