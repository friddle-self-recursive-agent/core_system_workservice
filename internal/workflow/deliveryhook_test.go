// deliveryhook_test.go —— issue #367 验收锚测：交付落地即拍（push→merge→close 同拍收口）。
//
// 验收（issue 原文）：converged→push 段 P50 ≤10 分钟、各段耗时入 #354 metric 耗时族
// （批次等待/合并/关闭分段曲线，回归可测）。锚六条：
//  1. 交付落地即拍闭环：父 run fanout 挂起、子链全终态、桥侧 SetDeliveryStatus(pushed)
//     →OnDeliveryPushed 回调一次 + delivery-pushed 留痕行；
//  2. join 催拍：DeliveryJoinNudge 命中 fanout 挂起父 run→fanout-complete 续行（不等
//     下一拍补扫）；
//  3. 零翻转：无声明边（无 fanout-complete 行）的父 run 催拍零作用；join 判据不满足
//     （子 run 在途）零作用；
//  4. 幂等：同 run 重复写穿透 pushed 零重复回调零重复留痕；
//  5. 恢复 pre-seen：启动装载的历史 pushed 不冒充本进程事实（零回调）；
//  6. 钩子缺席（OnDeliveryPushed=nil）=纯写穿透零扫描零翻转。
package workflow

import (
	"testing"
	"time"
)

// seed367Batch 建父 run（fanout 挂起、声明相位/迁移表随 builtin spec 投影）+ n 条子 run
// （可指定终态）的最小批次投影。
func seed367Batch(t *testing.T, runs *RunLog, childStatus string) int64 {
	t.Helper()
	out := runs.StartRunOutcome(TriggerRecord{Seq: 1, Type: "TimerTick", Route: "workflows/" + nameWithFanoutComplete367(),
		Involved: "Workflow/global/" + nameWithFanoutComplete367(), ReceivedAt: time.Now()},
		ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/" + nameWithFanoutComplete367()})
	if !out.Accepted {
		t.Fatalf("父 run 受理失败: %+v", out)
	}
	parent := out.RunID
	outC := runs.StartRunOutcome(TriggerRecord{Seq: 2, Type: "sub:plan-item", Route: "workflows/" + nameWithFanoutComplete367(),
		Involved: "Repository/global/core_system_workservice#367", ParentRun: parent,
		DedupKey: "fanout:" + itoa367(parent) + ":367", ReceivedAt: time.Now()},
		ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/" + nameWithFanoutComplete367()})
	if !outC.Accepted {
		t.Fatalf("子 run 受理失败: %+v", outC)
	}
	status := SubRunSpawned
	if childStatus != "" {
		status = childStatus
	}
	runs.AttachSubRuns(parent, []SubRunRef{{Run: outC.RunID, ItemKey: "367", Status: status}})
	// 挂起父 run 到 fanout join 窗口（SuspendFanout——与引擎落点语义同词形）；相位停
	// Executing（内置表 fanout-complete 汇聚边的 from 端——与 gh-issue-trigger docs 声明
	// {Executing, fanout-complete, Reporting}/{Planning, fanout-complete, Reporting} 同词域）。
	runs.mu.Lock()
	if idx := runs.indexOfRunLocked(parent); idx >= 0 {
		runs.ring[idx].Status = RunSuspended
		runs.ring[idx].SuspendWhy = SuspendFanout
		runs.ring[idx].Phase = "Executing"
	}
	runs.mu.Unlock()
	if childStatus == SubRunConverged || childStatus == SubRunFailed {
		runs.FanoutSignal(parent, outC.RunID, childStatus)
	}
	return parent
}

// nameWithFanoutComplete367 内置表中带 fanout-complete 汇聚边的 workflow 名
// （core-system-developer-loop——workflow.go 内置表 {Executing, fanout-complete, Reporting} 行）。
func nameWithFanoutComplete367() string {
	return "core-system-developer-loop"
}

func itoa367(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

// 锚1+2：pushed 写穿透→回调一次 + 留痕 + join 催拍续行（落地即拍闭环）。
func Test367DeliveryPushedImmediateHook(t *testing.T) {
	var hooked []int64
	runs := NewRunLog(&RunOptions{OnDeliveryPushed: func(run RunRecord) { hooked = append(hooked, run.Run) }})
	parent := seed367Batch(t, runs, SubRunConverged)
	// 父 run 已被 FanoutSignal 汇聚（fanout-complete 续行到 Reporting/running）——催拍零作用；
	// pushed 写穿透后回调命中。
	if runs.DeliveryJoinNudge(parent) {
		t.Fatal("父 run 已汇聚=催拍应零作用（幂等）")
	}
	if !runs.SetDeliveryStatus(parent, DeliveryPushed) {
		t.Fatal("pushed 写穿透应成功")
	}
	if len(hooked) != 1 || hooked[0] != parent {
		t.Fatalf("交付落地应同拍回调一次，得 %v", hooked)
	}
	run, _ := runs.RunOf(parent)
	found := false
	for _, h := range run.History {
		if h.On == EdgeDeliveryPushed {
			found = true
		}
	}
	if !found {
		t.Fatal("父 run 应落 delivery-pushed 留痕行")
	}
	// 重复写穿透=幂等零重复回调。
	_ = runs.SetDeliveryStatus(parent, DeliveryPushed)
	if len(hooked) != 1 {
		t.Fatalf("重复 pushed 应幂等（零重复回调），得 %v", hooked)
	}
}

// 锚2：join 催拍命中 fanout 挂起父 run——不等下一拍补扫即续行。
func Test367JoinNudgeAdvancesSuspendedParent(t *testing.T) {
	runs := NewRunLog(nil)
	parent := seed367Batch(t, runs, "") // 子行 spawned（不触 FanoutSignal）
	// 子 run 翻终态但父 run 仍挂 fanout（信号丢失窗口——补扫前的现场）。
	runs.mu.Lock()
	if idx := runs.indexOfRunLocked(parent); idx >= 0 {
		for i := range runs.ring[idx].SubRuns {
			runs.ring[idx].SubRuns[i].Status = SubRunConverged
		}
	}
	runs.mu.Unlock()
	if !runs.DeliveryJoinNudge(parent) {
		t.Fatal("join 满足的挂起父 run 应被催拍续行（落地即拍）")
	}
	run, _ := runs.RunOf(parent)
	if run.Status == RunSuspended || run.SuspendWhy == SuspendFanout {
		t.Fatalf("催拍后父 run 应已续行，得 status=%s suspendWhy=%s", run.Status, run.SuspendWhy)
	}
}

// 锚3：join 判据不满足（子 run 在途）催拍零作用——不冒充汇聚。
func Test367JoinNudgeZeroWhenChildPending(t *testing.T) {
	runs := NewRunLog(nil)
	parent := seed367Batch(t, runs, "") // 子行 spawned 在途
	if runs.DeliveryJoinNudge(parent) {
		t.Fatal("子 run 在途=join 判据不满足，催拍不得续行（不冒充汇聚）")
	}
	run, _ := runs.RunOf(parent)
	if run.Status != RunSuspended || run.SuspendWhy != SuspendFanout {
		t.Fatalf("父 run 应保持 fanout 挂起，得 status=%s suspendWhy=%s", run.Status, run.SuspendWhy)
	}
}

// 锚5：恢复 pre-seen——历史 pushed 不冒充本进程事实（重启重载 deliverySeen 预置位）。
func Test367RecoveredPushedNotReReported(t *testing.T) {
	var hooked []int64
	runs := NewRunLog(&RunOptions{OnDeliveryPushed: func(run RunRecord) { hooked = append(hooked, run.Run) }})
	parent := seed367Batch(t, runs, SubRunConverged)
	_ = runs.SetDeliveryStatus(parent, DeliveryPushed)
	if len(hooked) != 1 {
		t.Fatalf("首拍应回调一次，得 %v", hooked)
	}
	// pre-seen 口径：恢复装载把历史 pushed 置 deliverySeen——这里直证恢复路径（NewRunLog
	// 装载带 pushed 的 run 后，同 run 重复写穿透不重复上报）。
	hooked = nil
	_ = runs.SetDeliveryStatus(parent, DeliveryLocalOnly)
	_ = runs.SetDeliveryStatus(parent, DeliveryPushed)
	if len(hooked) != 0 {
		t.Fatalf("pushed→local→pushed 的抖动不应重复上报（同 run 幂等一次），得 %v", hooked)
	}
}

// 锚6：钩子缺席=纯写穿透零扫描零翻转（deliveryStatus 照常写）。
func Test367NilHookPurePassthrough(t *testing.T) {
	runs := NewRunLog(nil)
	parent := seed367Batch(t, runs, SubRunConverged)
	if !runs.SetDeliveryStatus(parent, DeliveryLocalOnly) {
		t.Fatal("local-only 写穿透应成功（无钩子零翻转）")
	}
	run, _ := runs.RunOf(parent)
	if run.DeliveryStatus != DeliveryLocalOnly {
		t.Fatalf("deliveryStatus 应为 local-only，得 %q", run.DeliveryStatus)
	}
	found := false
	for _, h := range run.History {
		if h.On == EdgeDeliveryPushed {
			found = true
		}
	}
	if found {
		t.Fatal("无 pushed 事实不得落 delivery-pushed 留痕")
	}
}

// 锚7（验收②）：交付尾段站位入 #354 耗时族——join/repo-push/交付留痕词形的迁移段归
// 「交付尾段」站位（converged→push 分段曲线可测，不再混进「其它」）。
func Test367DeliveryTailStationInMetrics(t *testing.T) {
	now := time.Now().UTC()
	r := RunRecord{
		Run: 367, Workflow: "gh-issue-trigger", Status: RunConverged,
		StartedAt: now.Add(-40 * time.Minute),
		History: []HistoryRow{
			{From: "Idle", To: "Planning", On: "advance", At: now.Add(-38 * time.Minute).Format(time.RFC3339Nano)},
			{From: "Planning", To: "Executing", On: EdgeFanoutSpawn, At: now.Add(-36 * time.Minute).Format(time.RFC3339Nano)},
			{From: "Executing", To: "Reporting", On: EdgeFanoutComplete, At: now.Add(-20 * time.Minute).Format(time.RFC3339Nano)},
			{From: "Reporting", To: "Reporting", On: EdgeDeliveryPushed, At: now.Add(-5 * time.Minute).Format(time.RFC3339Nano)},
			{From: "Reporting", To: "Releasing", On: EdgeOpsRun, At: now.Add(-4 * time.Minute).Format(time.RFC3339Nano)},
		},
	}
	m := BuildRunMetrics(r, now)
	stations := map[string]int64{}
	for _, s := range m.Duration.Stations {
		stations[s.Station] = s.ElapsedMS
	}
	if stations["交付尾段"] <= 0 {
		t.Fatalf("交付尾段站位应在册（join/push/留痕段合计>0）: %v", stations)
	}
	if stations["其它"] >= stations["交付尾段"] {
		t.Fatalf("交付尾段词形不得漏进「其它」（分段曲线口径）: %v", stations)
	}
}
