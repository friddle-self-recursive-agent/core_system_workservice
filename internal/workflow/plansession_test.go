package workflow

import (
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
)

// planLoopSpec 测试声明：DocApplied 直接切入 Planning（plan-design 节点），完成续行后
// advance 到 Executing（developer-system 节点）——即 issue #52 的执行链形状。
var planLoopSpec = SpecView{
	Phases: []string{"Idle", "Analyzing", "AwaitingApproval", "Planning", "Executing", "Verifying", "Deploying", "Reporting"},
	Transitions: []TransitionRow{
		{From: "Idle", On: "entry:DocApplied", To: "Planning"},
		{From: "Idle", On: "advance", To: "Analyzing"},
		{From: "Analyzing", On: "advance", To: "AwaitingApproval"},
		{From: "AwaitingApproval", On: "advance", To: "Planning"},
		{From: "Planning", On: "advance", To: "Executing"},
		{From: "Executing", On: "advance", To: "Verifying"},
		{From: "Verifying", On: "advance", To: "Deploying"},
		{From: "Deploying", On: "advance", To: "Reporting"},
	},
	Nodes: []NodeView{
		{Name: "plan-design", Phase: "Planning", Unit: "agent", Op: "plan-design", Executor: "dsh",
			Outputs: []string{"PlanDoc", "ImplDoc"}},
		{Name: "developer-system", Phase: "Executing", Unit: "service", Service: "developer-system", Op: "develop"},
	},
	PlanSession: &PlanSessionView{Enabled: true, Agent: "agent/global/plan-agent", Outputs: []string{"PlanDoc", "ImplDoc"}},
}

type fakePlanSpawner struct{ seen []spawnReq }

func (f *fakePlanSpawner) SpawnPlanSession(run RunRecord, node NodeView) {
	f.seen = append(f.seen, spawnReq{run: run, node: node})
}

func applyRunRec() TriggerRecord {
	return TriggerRecord{
		Seq: 1, EventID: "ev-apply", Type: "DocApplied", DedupKey: "apply:doc:1",
		At: time.Now(), ReceivedAt: time.Now(), Route: "workflows/core-system-developer-loop",
		Involved: "Repository/global/core_system_workservice#52",
		Exec:     ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/core-system-developer-loop"},
	}
}

// apply→plan 相位挂起+拉起→真实 sessionId 续行→Executing 前存在 plan 轨迹行（issue #52 判据）。
func TestPlanSessionApplyChainVisible(t *testing.T) {
	spawner := &fakePlanSpawner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return planLoopSpec }), PlanSessions: spawner,
		ServiceSpawns: &fakeSpawner{} }) // #174 后无 spawner 落 service 节点=显式失败；本测专注 plan 链，挂一个拉起替身保持既有挂起语义
	runs.StartRun(applyRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/core-system-developer-loop"})

	st := runs.State()
	last := st.Runs[len(st.Runs)-1]
	// apply 后不直落 Executing——停在 Planning 的 plan-design 节点挂起。
	if last.Phase != "Planning" || last.Status != RunSuspended || last.SuspendWhy != SuspendPlan {
		t.Fatalf("apply 首步应停在 plan 相位挂起: %s/%s/%s", last.Phase, last.Status, last.SuspendWhy)
	}
	if len(last.History) < 2 || last.History[0].On != "entry:DocApplied" || last.History[0].To != "Planning" {
		t.Fatalf("entry:DocApplied 切入 Planning 轨迹缺失: %+v", last.History)
	}
	if h := last.History[len(last.History)-1]; h.On != EdgePlanSpawn || h.To != "Planning" {
		t.Fatalf("plan 拉起行 on/to=%s/%s，欲 plan-session-spawn/Planning", h.On, h.To)
	}
	if len(spawner.seen) != 1 || spawner.seen[0].node.Op != "plan-design" ||
		len(spawner.seen[0].node.Outputs) != 2 {
		t.Fatalf("plan 拉起投影不符: %+v", spawner.seen)
	}
	// 挂起态不被推进拍重复触发。
	runs.Advance()
	if len(spawner.seen) != 1 {
		t.Fatalf("plan 挂起态被重复拉起: %d", len(spawner.seen))
	}
	// 会话锚回执回填（拉起在途即可下钻——可见性红线，不等完成信号）。
	if !runs.AttachPlanSessionID(last.Run, "dsh-plan-52") {
		t.Fatal("plan 会话锚回填应命中挂起 run")
	}
	st = runs.State()
	last = st.Runs[len(st.Runs)-1]
	if last.SessionID != "dsh-plan-52" {
		t.Fatalf("run.SessionID 未回填: %q", last.SessionID)
	}
	spawnRow := last.History[len(last.History)-1]
	if spawnRow.On != EdgePlanSpawn || spawnRow.SessionID != "dsh-plan-52" {
		t.Fatalf("plan 拉起行会话锚未回填: %+v", spawnRow)
	}

	// 完成信号携带真实 dsh sessionId + 产物深链 → 续行 + 留痕。
	arts := []PlanArtifact{{DocType: "PlanDoc", Name: "PlanDoc-core-system-workservice-52"},
		{DocType: "ImplDoc", Name: "ImplDoc-core-system-workservice"}}
	runs.PlanSignal(TriggerRecord{Type: SignalPlanDone, Involved: "Workflow/global/core-system-developer-loop"}, "dsh-plan-52", arts)
	st = runs.State()
	last = st.Runs[len(st.Runs)-1]
	if last.Status != RunRunning || last.SuspendWhy != "" || last.SessionID != "dsh-plan-52" {
		t.Fatalf("续行后状态/因由/session=%s/%s/%s", last.Status, last.SuspendWhy, last.SessionID)
	}
	resume := last.History[len(last.History)-1]
	if resume.On != EdgePlanResume || resume.SessionID != "dsh-plan-52" {
		t.Fatalf("续行行 on/session=%s/%s，欲 plan-session-resume/dsh-plan-52", resume.On, resume.SessionID)
	}
	if len(last.PlanArtifacts) != 2 || last.PlanArtifacts[0].DocType != "PlanDoc" {
		t.Fatalf("产物深链未随 run 留痕: %+v", last.PlanArtifacts)
	}

	// 下一拍沿表到 Executing——Executing 前 history 已有非空 sessionId 的 plan 行（判据）。
	runs.Advance()
	st = runs.State()
	last = st.Runs[len(st.Runs)-1]
	if last.Phase != "Executing" || last.Status != RunSuspended || last.SuspendWhy != SuspendService {
		t.Fatalf("续行后应推进至 Executing 并挂起拉起（#174 后 service 落点即挂起）: %s/%s/%s", last.Phase, last.Status, last.SuspendWhy)
	}
	planSeen := false
	for _, h := range last.History {
		if h.To == "Executing" {
			break // 到达 Executing 即停——plan 行须在其之前
		}
		if (h.On == EdgePlanSpawn || h.On == EdgePlanResume) && h.SessionID != "" {
			planSeen = true
		}
	}
	if !planSeen {
		t.Fatalf("Executing 前无带 sessionId 的 plan 轨迹行: %+v", last.History)
	}
}

// 零翻转口径：PlanSessions 缺席（nil）——plan-design 节点照旧纯查表推进，apply 直落 Executing。
func TestPlanSessionZeroFlipWithoutHook(t *testing.T) {
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return planLoopSpec })})
	runs.StartRun(applyRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/core-system-developer-loop"})
	st := runs.State()
	last := st.Runs[len(st.Runs)-1]
	if last.Phase != "Executing" || last.Status != RunRunning {
		t.Fatalf("零翻转 apply 应直落 Executing: %s/%s", last.Phase, last.Status)
	}
	for _, h := range last.History {
		if h.On == EdgePlanSpawn {
			t.Fatalf("零翻转不应有 plan 拉起行: %+v", last.History)
		}
	}
}

// 异锚/非 plan 信号零作用（裸迁移原语防御面）。
func TestPlanSignalWrongTypeOrAnchorNoop(t *testing.T) {
	spawner := &fakePlanSpawner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return planLoopSpec }), PlanSessions: spawner})
	runs.StartRun(applyRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/core-system-developer-loop"})
	runs.PlanSignal(TriggerRecord{Type: "Other", Involved: "Workflow/global/core-system-developer-loop"}, "x", nil)
	runs.PlanSignal(TriggerRecord{Type: SignalPlanDone, Involved: "Workflow/other/wf"}, "x", nil)
	last := runs.State().Runs[0]
	if last.Status != RunSuspended || last.SuspendWhy != SuspendPlan {
		t.Fatalf("异锚/异类型信号误续行: %s/%s", last.Status, last.SuspendWhy)
	}
}

// 声明投影：plan-design 节点 outputs + spec.planSession adapter 解析（词形 {enabled, agent, outputs}）。
func TestPlanSessionSpecProjection(t *testing.T) {
	const doc = `apiVersion: core/v1
kind: Workflow
metadata: {name: core-system-developer-loop, scope: global}
spec:
  planSession: {enabled: true, agent: agent/global/plan-agent, outputs: [PlanDoc, ImplDoc]}
  phases:
    - {name: plan-design, phase: Planning, unit: agent, op: plan-design, executor: dsh, outputs: [PlanDoc, ImplDoc]}
`
	ds := DocsSpecs{Lookup: func(string) ([]byte, bool) { return []byte(doc), true }}
	view := ds.ResolveSpec("core-system-developer-loop")
	if view.PlanSession == nil || !view.PlanSession.Enabled || view.PlanSession.Agent != "agent/global/plan-agent" ||
		len(view.PlanSession.Outputs) != 2 {
		t.Fatalf("planSession adapter 投影不符: %+v", view.PlanSession)
	}
	if len(view.Nodes) != 1 || len(view.Nodes[0].Outputs) != 2 || view.Nodes[0].Op != "plan-design" {
		t.Fatalf("plan-design 节点 outputs 投影不符: %+v", view.Nodes)
	}
	// 未声明=零翻转（不冒充点亮）。
	ds2 := DocsSpecs{Lookup: func(string) ([]byte, bool) { return []byte("spec: {phases: [Idle]}"), true }}
	if ds2.ResolveSpec("x").PlanSession != nil {
		t.Fatal("未声明 planSession 不应投影")
	}
}

// 拉起投影环生命周期：受理/会话锚回填/完成幂等。
func TestPlanSessionLogLifecycle(t *testing.T) {
	log := NewPlanSessionLog(nil)
	rec := log.Dispatch(PlanSessionRecord{Run: 7, Workflow: "wf", Node: "plan-design", Phase: "Planning", Outputs: []string{"PlanDoc"}})
	if rec.Seq != 1 || rec.Status != SpawnPlanSpawned {
		t.Fatalf("受理词形不符: %+v", rec)
	}
	if again := log.Dispatch(PlanSessionRecord{Run: 7, Workflow: "wf", Node: "plan-design", Phase: "Planning"}); again.Seq != 0 {
		t.Fatalf("同 run 同节点重复受理应单飞: %+v", again)
	}
	if !log.AttachSession(1, "dsh-plan-7") {
		t.Fatal("会话锚回填应成功")
	}
	if log.AttachSession(1, "  ") {
		t.Fatal("空会话锚不应回填")
	}
	done, sess, ok := log.MarkCompleted(7, "plan-design", SpawnPlanCompleted)
	if !ok || sess != "dsh-plan-7" || done.Status != SpawnPlanCompleted {
		t.Fatalf("完成回填不符: %+v/%s/%v", done, sess, ok)
	}
	if _, _, ok := log.MarkCompleted(7, "plan-design", SpawnPlanCompleted); ok {
		t.Fatal("重复完成信号应幂等 noop")
	}
	if st := log.State(); st.Spawned != 1 || len(st.Records) != 1 {
		t.Fatalf("投影快照不符: %+v", st)
	}
}

// hub 完成信号转发（BindPlanSignals 能力面）。
type fakePlanSignalSink struct{ seen []TriggerRecord }

func (f *fakePlanSignalSink) PlanSignal(rec TriggerRecord) { f.seen = append(f.seen, rec) }

func TestHubForwardsPlanSessionSignal(t *testing.T) {
	sink := &fakePlanSignalSink{}
	hub := NewTriggerHub(&TriggerOptions{})
	hub.BindPlanSignals(sink)
	hub.record(eventbus.Event{Type: SignalPlanDone, Involved: "Workflow/global/core-system-developer-loop", Level: "info"})
	if len(sink.seen) != 1 || sink.seen[0].Type != SignalPlanDone {
		t.Fatalf("hub 未转发 plan 完成信号: %+v", sink.seen)
	}
	hub.record(eventbus.Event{Type: "Other", Involved: "Workflow/global/core-system-developer-loop", Level: "info"})
	if len(sink.seen) != 1 {
		t.Fatalf("异类型事件不应转发: %d", len(sink.seen))
	}
}
