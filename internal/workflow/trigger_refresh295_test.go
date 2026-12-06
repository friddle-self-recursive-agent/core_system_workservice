// trigger_refresh295_test.go —— issue #295 验收：
// ① workflow 对象注册 → dispatch 表热刷新含其 route → 事件投递产 run；
// ② 未注册 route 的事件 → dead-letter 留痕 + DispatchMissed 计数 + OnSignalMissed 回执
//（缺口可见不静默——原零回执静默缺口）。
package workflow

import (
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// wfDoc workflow-session-analysis 同构声明（triggers.events.types 订阅 RunBatchDone）。
func wfDoc(name string, types ...string) WorkflowDoc {
	raw := "apiVersion: core/v1\nkind: Workflow\nmetadata:\n  name: " + name + "\nspec:\n  triggers:\n    events:\n      types:\n"
	for _, t := range types {
		raw += "        - " + t + "\n"
	}
	return WorkflowDoc{Scope: "global", Name: name, Raw: []byte(raw)}
}

func publishType(t *testing.T, b *eventbus.Bus, typ, involved string) {
	t.Helper()
	e := eventbus.Event{Type: typ, Source: "core", Involved: involved, Level: "info",
		DedupKey: typ + ":" + involved + ":" + time.Now().Format(time.RFC3339Nano)}
	if err := b.Publish(&e); err != nil {
		t.Fatalf("发布 %s: %v", typ, err)
	}
}

func TestIssue295RefreshDispatchRoutesRunBatchDone(t *testing.T) {
	b := eventbus.NewBus(nil)
	runs := NewRunLog(nil)
	h := NewTriggerHub(nil)
	h.BindRuns(runs)
	h.WireExecutor(ExecWorkflow)

	// 装配拍：只有显式表（无 workflow-session-analysis）——对象尚未注册。
	explicit := []scheme.DispatchRule{{On: "DocApplied", For: "owner:*", Dispatch: "owner-workflow"}}
	stop := h.AttachDispatch(b, explicit)
	defer stop()

	// 对象注册前：RunBatchDone 不在订阅集合（这正是 issue #295 的生产缺口——事件停在
	// 总线，0 条 TriggerRecord、0 run）。
	publishType(t, b, "RunBatchDone", "Workflow/global/workflow-session-analysis")
	if st := h.State(); st.Received != 0 || len(runs.State().Runs) != 0 {
		t.Fatalf("刷新前事件不应进触发管线: received=%d runs=%d", st.Received, len(runs.State().Runs))
	}

	// 对象 apply（DocApplied 触发）→ 热刷新：隐式行进表 + RunBatchDone 增订。
	implicit := ImplicitDispatchRules([]WorkflowDoc{wfDoc("workflow-session-analysis", "RunBatchDone")})
	h.RefreshDispatch(b, append(append([]scheme.DispatchRule{}, explicit...), implicit...))

	// 决策面：route=workflows/workflow-session-analysis，executor=workflow、wired=true。
	d := h.Resolve("RunBatchDone", "Workflow/global/workflow-session-analysis")
	if !d.Matched || d.Route != "workflows/workflow-session-analysis" ||
		d.Exec.Executor != ExecWorkflow || d.Exec.Target != "workflow-session-analysis" || !d.Exec.Wired {
		t.Fatalf("刷新后决策不符: %+v", d)
	}
	// 订阅面：RunBatchDone 已入订阅集合。
	found := false
	for _, typ := range h.State().Types {
		if typ == "RunBatchDone" {
			found = true
		}
	}
	if !found {
		t.Fatalf("刷新后 RunBatchDone 未入订阅集合: %v", h.State().Types)
	}

	// 事件投递 → 产 run（引擎同款路由→StartRun 通路）。
	publishType(t, b, "RunBatchDone", "Workflow/global/workflow-session-analysis")
	deadline := time.After(time.Second)
	for len(runs.State().Runs) == 0 {
		select {
		case <-deadline:
			t.Fatalf("刷新后事件投递未产 run（runs=%d）", len(runs.State().Runs))
		case <-time.After(time.Millisecond):
		}
	}
	run := runs.State().Runs[len(runs.State().Runs)-1]
	if run.Route != "workflows/workflow-session-analysis" {
		t.Fatalf("run route 不符: %q", run.Route)
	}
}

func TestIssue295UnroutedEventGetsSignalMissReceipt(t *testing.T) {
	b := eventbus.NewBus(nil)
	h := NewTriggerHub(&TriggerOptions{OnSignalMissed: func(rec TriggerRecord, reason string) {
		// 回执闭包——经由闭包变量断言（不静默）。
		signalMissReceipts = append(signalMissReceipts, receipt295{typ: rec.Type, route: rec.Route, reason: reason})
	}})
	// 表内有 RunBatchDone 行但 for=scope:other/* —— 本 involved 未命中（路由缺口口径）。
	rules := []scheme.DispatchRule{{On: "RunBatchDone", For: "scope:other/*", Dispatch: "workflows/other-wf"}}
	stop := h.AttachDispatch(b, rules)
	defer stop()

	publishType(t, b, "RunBatchDone", "Workflow/global/workflow-session-analysis")
	st := waitState(t, h, 1)
	if st.DispatchMissed != 1 {
		t.Fatalf("DispatchMissed 应=1，得 %d", st.DispatchMissed)
	}
	if len(signalMissReceipts) != 1 {
		t.Fatalf("零命中回执应=1 条，得 %d", len(signalMissReceipts))
	}
	if signalMissReceipts[0].route != DeadLetterRoute || signalMissReceipts[0].reason == "" {
		t.Fatalf("回执词形不符: %+v", signalMissReceipts[0])
	}
	// 对照：命中行的事件不计数不回执（scope=other 命中 for 谓词）。
	publishType(t, b, "RunBatchDone", "Workflow/other/other-wf")
	waitState(t, h, 2)
	if st2 := h.State(); st2.DispatchMissed != 1 || len(signalMissReceipts) != 1 {
		t.Fatalf("命中行不应计入零命中: missed=%d receipts=%d", st2.DispatchMissed, len(signalMissReceipts))
	}
}

// receipt295 / signalMissReceipts 回执断言锚（包级变量——钩子闭包写入）。
type receipt295 struct {
	typ, route, reason string
}

var signalMissReceipts []receipt295

func TestIssue295FallbackDeadLetterRowDoesNotShadow(t *testing.T) {
	b := eventbus.NewBus(nil)
	runs := NewRunLog(nil)
	h := NewTriggerHub(nil)
	h.BindRuns(runs)
	h.WireExecutor(ExecWorkflow)

	// 生产同构：显式表尾 {on: "*", for: any, dispatch: dead-letter} 兜底行（115 实证 row=30）。
	table := []scheme.DispatchRule{
		{On: "LoopRequested", For: "any", Dispatch: "root-agent"}, // 显式行（生产 row=16）
		{On: Wildcard, For: "any", Dispatch: DeadLetterRoute},     // 死信兜底行（生产 row=30）
	}
	stop := h.AttachDispatch(b, table)
	defer stop()

	// ① 未注册对象的事件：兜底行不算命中——落合成死信（Matched=false）且计 dispatchMissed。
	publishType(t, b, "RunBatchDone", "Workflow/global/workflow-session-analysis")
	st := waitState(t, h, 1)
	if st.DispatchMissed != 1 {
		t.Fatalf("兜底行吞事件必须计 dispatchMissed，得 %d", st.DispatchMissed)
	}
	if d := h.Resolve("RunBatchDone", "Workflow/global/workflow-session-analysis"); d.Matched || d.Row != NoRow || d.Route != DeadLetterRoute {
		t.Fatalf("兜底行不应算命中（应合成死信 row=-1）: %+v", d)
	}

	// ② 对象注册热刷新：隐式行进表后事件命中 workflow 行并产 run。
	implicit := ImplicitDispatchRules([]WorkflowDoc{wfDoc("workflow-session-analysis", "RunBatchDone", "LoopRequested")})
	h.RefreshDispatch(b, append(append([]scheme.DispatchRule{}, table...), implicit...))

	d := h.Resolve("RunBatchDone", "Workflow/global/workflow-session-analysis")
	if !d.Matched || d.Route != "workflows/workflow-session-analysis" || !d.Exec.Wired {
		t.Fatalf("刷新后 RunBatchDone 应命中隐式 workflow 行: %+v", d)
	}
	publishType(t, b, "RunBatchDone", "Workflow/global/workflow-session-analysis")
	deadline := time.After(time.Second)
	for len(runs.State().Runs) == 0 {
		select {
		case <-deadline:
			t.Fatalf("兜底行在场时刷新后事件未产 run")
		case <-time.After(time.Millisecond):
		}
	}

	// ③ LoopRequested：显式 root-agent 行在前（单行投影语义不变），但隐式 workflow 行同拍多目标产 run。
	dl := h.Resolve("LoopRequested", "Workflow/global/workflow-session-analysis")
	if !dl.Matched || dl.Route != "root-agent" {
		t.Fatalf("显式行在前投影语义不应翻: %+v", dl)
	}
	if all := h.ResolveAll("LoopRequested", "Workflow/global/workflow-session-analysis"); len(all) != 2 {
		t.Fatalf("LoopRequested 应双命中（显式+隐式），得 %d", len(all))
	}
	n0 := len(runs.State().Runs)
	publishType(t, b, "LoopRequested", "Workflow/global/workflow-session-analysis")
	deadline = time.After(time.Second)
	for len(runs.State().Runs) == n0 {
		select {
		case <-deadline:
			t.Fatalf("被显式行截住的隐式行未多目标产 run")
		case <-time.After(time.Millisecond):
		}
	}
}
