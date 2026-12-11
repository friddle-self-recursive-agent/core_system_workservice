// docinsync476_test.go —— #476 doc 环（doc-insync-loop）验收：
//   ① 注册面：builtinSet 在册（IsBuiltin/undeletable 判据）、发行面=builtin-optional
//     （出厂 enabled=false——BuiltinDefaultDisabled=true）、设计锚声明在册（tracebasis）；
//   ② enabled 门拦词形（复用 #473 TestStartRunEnabledGateIssue473 口径）：出厂关断下
//     DocApplied 事件入口门拦（run 零落∧disabled 计数可见）、manual 显式意图放行带
//     disabled-rule-manual 词形；
//   ③ 相位机：DocApplied → entry:DocApplied 切入 doc-apply → 受理首步 advance 落
//     dev-flow → 逐拍 Advance 推进 report-archive → 序列尾零动作停（InSync 归档锚）；
//     manual 入口无 entry 边=受理首步落 doc-apply（手动入口同环）；
//   ④ 接线：dispatch 多目标路由——DocApplied 命中 owner-workflow 行与 doc-insync-loop 行
//     各拉各的（同事件双目标、同目标去重一次——issue 环/环互不依赖的机读实证）。
package workflow

import (
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func docLoopEventRec(seq int64) TriggerRecord {
	return TriggerRecord{Seq: seq, Type: "DocApplied", Source: "apply",
		Involved: "DesignDoc/repo/path", ReceivedAt: time.Now(),
		Route: "workflows/doc-insync-loop"}
}

func docLoopManualRec(seq int64) TriggerRecord {
	return TriggerRecord{Seq: seq, Type: "ManualRun", Source: "manual",
		ReceivedAt: time.Now(), Route: "workflows/doc-insync-loop"}
}

var docLoopBind = ExecutorBinding{Executor: ExecWorkflow, Target: "doc-insync-loop"}

func Test476DocInsyncLoopRegistration(t *testing.T) {
	if !IsBuiltin("doc-insync-loop") {
		t.Fatal("① doc-insync-loop 应在 builtinSet 在册（undeletable 判据）")
	}
	if DistTier("doc-insync-loop") != DistBuiltinOptional {
		t.Fatalf("① 发行面应为 builtin-optional（出厂 enabled=false），得 %s", DistTier("doc-insync-loop"))
	}
	if !BuiltinDefaultDisabled("doc-insync-loop") {
		t.Fatal("① 出厂关断判据应成立（BuiltinDefaultDisabled=true）")
	}
	spec := Builtin("doc-insync-loop")
	want := []Phase{Idle, PhaseDocApply, PhaseDevFlow, PhaseReportArchive}
	if len(spec.Phases) != len(want) {
		t.Fatalf("① 相位序列应 doc-apply→dev-flow→report-archive：%v", spec.Phases)
	}
	for i, p := range want {
		if spec.Phases[i] != p {
			t.Fatalf("① 相位[%d]=%s 应为 %s", i, spec.Phases[i], p)
		}
	}
	if to, ok := spec.Can(Idle, "entry:DocApplied"); !ok || to != PhaseDocApply {
		t.Fatalf("① entry:DocApplied 入口边应 Idle→doc-apply：to=%s ok=%v", to, ok)
	}
}

func Test476DocInsyncLoopEnabledGate(t *testing.T) {
	// 出厂关断（零 EnabledRules 注入=BuiltinDefaultDisabled 兜底）：事件入口门拦。
	gated := NewRunLog(&RunOptions{})
	gated.StartRunOutcome(docLoopEventRec(1), docLoopBind)
	if st := gated.State(); len(st.Runs) != 0 || st.Disabled != 1 {
		t.Fatalf("② 出厂关断 DocApplied 事件入口应门拦（run 零落∧disabled 可见）: %+v", st)
	}
	// manual=显式主体意图放行（显式 spec.enabled=false 时带 disabled-rule-manual 词形）。
	gatedOff := NewRunLog(&RunOptions{EnabledRules: EnabledFunc(func(name string) (bool, bool) { return false, true })})
	out := gatedOff.StartRunOutcome(docLoopManualRec(2), docLoopBind)
	if !out.Accepted || out.Reason != StartReasonDisabledManual || len(gatedOff.State().Runs) != 1 {
		t.Fatalf("② manual 应放行且带 disabled-rule-manual 词形: out=%+v st=%+v", out, gatedOff.State())
	}
	// 出厂关断下 manual 同放行（无 EnabledRules 注入=BuiltinDefaultDisabled 兜底分支，
	// manual 免门拦受理照常）。
	out2 := gated.StartRunOutcome(docLoopManualRec(5), docLoopBind)
	if !out2.Accepted || len(gated.State().Runs) != 1 {
		t.Fatalf("② 出厂关断下 manual 应放行: out=%+v st=%+v", out2, gated.State())
	}
	// 显式 enabled=false 同门拦（#473 spec.enabled 语义——doc 环与 issue 环开关各自独立，
	// gh-issue-trigger 开关不影响本环判定锚）。
	off := NewRunLog(&RunOptions{EnabledRules: EnabledFunc(func(name string) (bool, bool) {
		return name != "doc-insync-loop", true // doc 环=false，其余（issue 环）=true
	})})
	off.StartRunOutcome(docLoopEventRec(3), docLoopBind)
	if st := off.State(); len(st.Runs) != 0 || st.Disabled != 1 {
		t.Fatalf("② spec.enabled=false 事件入口应门拦: %+v", st)
	}
	// enabled=true：事件照落（安装者显式开启面）。
	on := NewRunLog(&RunOptions{EnabledRules: EnabledFunc(func(name string) (bool, bool) { return true, true })})
	on.StartRunOutcome(docLoopEventRec(4), docLoopBind)
	if st := on.State(); len(st.Runs) != 1 || st.Disabled != 0 {
		t.Fatalf("② enabled=true DocApplied 事件照落: %+v", st)
	}
}

func Test476DocInsyncLoopPhaseMachine(t *testing.T) {
	r := NewRunLog(&RunOptions{EnabledRules: EnabledFunc(func(name string) (bool, bool) { return true, true })})
	r.StartRunOutcome(docLoopEventRec(1), docLoopBind)
	run := r.State().Runs[0]
	// entry:DocApplied 切入 doc-apply，受理首步 advance 落 dev-flow。
	if run.Phase != string(PhaseDevFlow) || run.Status != RunRunning {
		t.Fatalf("③ DocApplied run 应落 dev-flow（entry 切入 doc-apply 后受理首步 advance）: phase=%s status=%s", run.Phase, run.Status)
	}
	r.Advance() // dev-flow → report-archive
	if run = r.State().Runs[0]; run.Phase != string(PhaseReportArchive) {
		t.Fatalf("③ 逐拍推进应到 report-archive: phase=%s", run.Phase)
	}
	r.Advance() // 序列尾零动作停（收敛终态——归档回 InSync 锚）
	if run = r.State().Runs[0]; run.Phase != string(PhaseReportArchive) || run.Status != RunConverged {
		t.Fatalf("③ 序列尾应收敛停（归档回 InSync 锚）: phase=%s status=%s", run.Phase, run.Status)
	}
	// manual 入口：无 entry 边=受理首步自 Idle 落 doc-apply。
	m := NewRunLog(&RunOptions{EnabledRules: EnabledFunc(func(name string) (bool, bool) { return true, true })})
	m.StartRunOutcome(docLoopManualRec(2), docLoopBind)
	if run = m.State().Runs[0]; run.Phase != string(PhaseDocApply) {
		t.Fatalf("③ manual 入口应落 doc-apply（手动触发全量重渲染同环）: phase=%s", run.Phase)
	}
}

// Test476DocInsyncLoopDispatchWire dispatch 多目标接线：DocApplied 同事件命中
// owner-workflow 行（issue 环对账锚）与 doc-insync-loop 行（doc 环）——各拉各的、
// 互不依赖（两目标执行绑定都在，同目标去重一次）。
func Test476DocInsyncLoopDispatchWire(t *testing.T) {
	rules := []scheme.DispatchRule{
		{On: "DocApplied", For: "owner:*", Dispatch: "owner-workflow"},
		{On: "DocApplied", For: "any", Dispatch: "workflows/doc-insync-loop"},
	}
	bus := eventbus.NewBus(nil)
	h := NewTriggerHub(nil)
	stop := h.AttachDispatch(bus, rules)
	defer stop()
	e := eventbus.Event{Type: "DocApplied", Source: "apply",
		Involved: "DesignDoc/repo/path", DedupKey: "apply:repo:path:1", Level: "info"}
	if err := bus.Publish(&e); err != nil {
		t.Fatalf("发布 DocApplied: %v", err)
	}
	all := h.ResolveAll("DocApplied", "DesignDoc/repo/path")
	if len(all) != 2 {
		t.Fatalf("④ DocApplied 应双目标命中（owner 行+doc 环行），得 %d: %+v", len(all), all)
	}
	sawDocLoop := false
	for _, d := range all {
		if d.Exec.Executor == ExecWorkflow && d.Exec.Target == "doc-insync-loop" {
			sawDocLoop = true
		}
	}
	if !sawDocLoop {
		t.Fatalf("④ 双目标应含 doc-insync-loop 执行绑定: %+v", all)
	}
}
