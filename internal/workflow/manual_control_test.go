// manual_control_test.go —— issue #278 run 人工介入控制内核验收：
//  1. skip：service 挂起 run 手动继续 → status 翻 running、history 落 on=manual-resume 行
//     （Actor+Note=操作主体+时间）、HumanIntervention 落 manual-resume 介入点、续行按表推进；
//  2. respawn：同节点再发一次 spawn（重派走既有派发通路）+ 介入点落 manual-respawn；
//  3. 审批闸挂起=显式拒绝（批准走 ApprovalGranted 事件通路，不旁路状态机）；
//  4. SetNodeParams：入参编辑落痕（旧值→新值）+ 重派 spawn 的节点 Params 合入人改形态；
//  5. 写穿透：动作随 run upsert 持久化（Store 侧车 nodeParams 恢复形态）。
package workflow

import (
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
)

// mcSpawnCapture service 启动投影捕获替身（证明重派再发一次 spawn + 载荷入参合入）。
type mcSpawnCapture struct {
	dispatched chan NodeView
}

func (c *mcSpawnCapture) SpawnFromRun(_ RunRecord, node NodeView) {
	if c.dispatched != nil {
		c.dispatched <- node
	}
}
func (c *mcSpawnCapture) RetireStaleServiceSpawn(int64, string) {}

// mcServiceSpec 单 service 节点表（Idle→Executing(service)→Reporting）。
var mcSpec = SpecView{
	Phases: []string{"Idle", "Executing", "Reporting"},
	Transitions: []TransitionRow{
		{From: "Idle", On: EdgeAdvance, To: "Executing"},
		{From: "Executing", On: EdgeAdvance, To: "Reporting"},
	},
	Nodes: []NodeView{
		{Name: "developer-system", Phase: "Executing", Unit: "service", Service: "developer-system", Op: "develop", Params: map[string]any{"priority": "low"}},
	},
}

func mcRunLog(t *testing.T, sp *mcSpawnCapture) *RunLog {
	t.Helper()
	return NewRunLog(&RunOptions{
		Specs:         SpecFunc(func(string) SpecView { return mcSpec }),
		ServiceSpawns: sp,
	})
}

// mcSuspendServiceRun 受理一条 run 并推进到 service 挂起（复用 Advance 单步机械——不走人工通路）。
func mcSuspendServiceRun(t *testing.T, r *RunLog) int64 {
	t.Helper()
	r.StartRun(TriggerRecord{
		Type: "ReconcileTick", DedupKey: "mc-" + time.Now().Format(time.RFC3339Nano),
		At: time.Now(), ReceivedAt: time.Now(), Route: "workflows/mc",
		Involved: "Task/global/mc-1", Exec: ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/mc"},
	}, mcExecBind)
	st := r.State()
	if len(st.Runs) == 0 {
		t.Fatal("run 未受理")
	}
	id := st.Runs[0].Run
	for i := 0; i < 5; i++ {
		r.Advance()
		cur := r.snapshotRun(t, id)
		if cur.Status == RunSuspended && cur.SuspendWhy == SuspendService {
			return id
		}
	}
	t.Fatalf("run 未落到 service 挂起: %+v", r.snapshotRun(t, id))
	return 0
}

func (r *RunLog) snapshotRun(t *testing.T, id int64) RunRecord {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(id)
	if idx < 0 {
		t.Fatalf("run %d 不在环内", id)
	}
	return r.ring[idx]
}

func TestStallSweepLeavesManagedStageForPlanRecovery(t *testing.T) {
	r := newStallTestLog(t, time.Now().Add(-2*DefaultSuspendedStallTimeout))
	r.ring[0].PlanInputs = &delivery.Bindings{}
	if failed := r.SuspendedStallSweepTick(); len(failed) != 0 {
		t.Fatalf("managed stage was closed by the fallback probe: %v", failed)
	}
	got := r.snapshotRun(t, 501)
	if got.Status != RunSuspended || len(got.History) != 1 || len(got.Interventions) != 0 {
		t.Fatal("fallback probe modified the plan stage")
	}
}

func TestManualResumeRequiresPlanRecovery(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  RunRecord
	}{
		{"reviewed preparation", RunRecord{PlanInputs: &delivery.Bindings{}, SuspendWhy: SuspendAgentCLI}},
		{"delivery", RunRecord{Delivery: &delivery.Assignment{}, SuspendWhy: SuspendService}},
		{"stage request", RunRecord{RunRequest: &RunRequest{Stage: "bootstrap"}, SuspendWhy: SuspendService}},
	} {
		for _, action := range []string{"skip", "respawn"} {
			t.Run(tc.name+"/"+action, func(t *testing.T) {
				r := mcRunLog(t, &mcSpawnCapture{})
				run := tc.run
				run.Run, run.Status, run.Phase, run.Nodes = 1, RunSuspended, "Executing", mcSpec.Nodes
				run.History = []HistoryRow{{On: EdgeAgentCLIError, To: run.Phase}}
				r.ring = []RunRecord{run}
				out := r.ManualResume(run.Run, action, "operator", "")
				if out.Applied || out.Busy || !strings.Contains(out.Reason, "变更计划") {
					t.Fatalf("expected plan recovery, got %+v", out)
				}
				got := r.snapshotRun(t, run.Run)
				if got.Status != RunSuspended || got.SuspendWhy != run.SuspendWhy || len(got.History) != 1 || len(got.Interventions) != 0 {
					t.Fatal("refused action changed the suspended attempt")
				}
			})
		}
	}
}

func TestManualResumeSkipService(t *testing.T) {
	r := mcRunLog(t, &mcSpawnCapture{})
	id := mcSuspendServiceRun(t, r)

	out := r.ManualResume(id, "skip", "console-operator:alice", "会话死了，跳过等待")
	if !out.Applied {
		t.Fatalf("skip 未受理: %+v", out)
	}
	run := r.snapshotRun(t, id)
	if run.Status != RunRunning || run.SuspendWhy != "" {
		t.Fatalf("skip 后应翻 running 且清挂起原因: %+v", run)
	}
	last := run.History[len(run.History)-1]
	if last.On != EdgeManualResume || last.Actor != "console-operator:alice" || !strings.Contains(last.Note, "console-operator:alice") {
		t.Fatalf("history 未落 manual-resume 行（主体+时间）: %+v", last)
	}
	foundIv := false
	for _, iv := range run.Interventions {
		if iv.Kind == InterventionManualResume && iv.Actor == "console-operator:alice" {
			foundIv = true
		}
	}
	if !foundIv {
		t.Fatalf("manual-resume 介入点缺席: %+v", run.Interventions)
	}
	// 续行后下轮 Advance 按声明表走（落 Reporting——纯查表，不旁路状态机）。
	r.Advance()
	run = r.snapshotRun(t, id)
	if run.Phase != "Reporting" {
		t.Fatalf("skip 后 advance 未按表续行: phase=%s", run.Phase)
	}
}

func (c *mcSpawnCapture) next(t *testing.T) NodeView {
	t.Helper()
	select {
	case node := <-c.dispatched:
		return node
	case <-time.After(2 * time.Second):
		t.Fatal("未收到节点派发")
		return NodeView{}
	}
}

func TestManualResumeRespawn(t *testing.T) {
	sp := &mcSpawnCapture{dispatched: make(chan NodeView, 4)}
	r := mcRunLog(t, sp)
	id := mcSuspendServiceRun(t, r)
	sp.next(t) // first dispatch
	out := r.ManualResume(id, "respawn", "console-operator:bob", "")
	if !out.Applied {
		t.Fatalf("respawn 未受理: %+v", out)
	}
	sp.next(t)
	run := r.snapshotRun(t, id)
	last := run.History[len(run.History)-1]
	if last.On != EdgeManualResume || !strings.Contains(last.Note, "重派本节点") {
		t.Fatalf("重派未落 manual-resume 留痕行: %+v", last)
	}
	found := false
	for _, iv := range run.Interventions {
		if iv.Kind == InterventionManualRespawn && iv.Node == "developer-system" {
			found = true
		}
	}
	if !found {
		t.Fatalf("manual-respawn 介入点缺席: %+v", run.Interventions)
	}
}

func TestManualResumeRefusesApprovalGate(t *testing.T) {
	gateSpec := SpecView{
		Phases: []string{"Idle", "AwaitingApproval", "Reporting"},
		Transitions: []TransitionRow{
			{From: "Idle", On: EdgeAdvance, To: "AwaitingApproval"},
			{From: "AwaitingApproval", On: SignalResume, To: "Reporting"},
		},
		Nodes:        []NodeView{{Name: "approval-gate", Phase: "AwaitingApproval", Unit: "gate"}},
		ApprovalMode: "human",
	}
	r := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return gateSpec })})
	r.StartRun(TriggerRecord{Type: "ReconcileTick", DedupKey: "mc-gate", At: time.Now(), ReceivedAt: time.Now(),
		Route: "workflows/mcgate", Involved: "Task/global/mc-2"}, ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/mcgate"})
	r.Advance()
	st := r.State()
	id := st.Runs[0].Run
	if r.snapshotRun(t, id).Status != RunSuspended {
		t.Fatalf("前置：run 应落审批挂起: %+v", r.snapshotRun(t, id))
	}
	out := r.ManualResume(id, "skip", "console-operator:alice", "")
	if out.Applied {
		t.Fatalf("审批闸挂起被放行（必须走 ApprovalGranted 通路）: %+v", out)
	}
	if !strings.Contains(out.Reason, "ApprovalGranted") {
		t.Fatalf("拒绝原因未指路批准通路: %s", out.Reason)
	}
}

func TestSetNodeParamsTrailAndRespawnInjection(t *testing.T) {
	sp := &mcSpawnCapture{dispatched: make(chan NodeView, 4)}
	r := mcRunLog(t, sp)
	id := mcSuspendServiceRun(t, r)
	sp.next(t) // first dispatch

	newV, ok := func() (string, bool) {
		_, nv, ok := r.SetNodeParams(id, "Executing", `{"priority":"high","extra":"人工补字段"}`, "console-operator:carol", "改优先级")
		return nv, ok
	}()
	if !ok {
		t.Fatal("SetNodeParams 未受理")
	}
	if newV != `{"priority":"high","extra":"人工补字段"}` {
		t.Fatalf("新值未归一化: %s", newV)
	}
	run := r.snapshotRun(t, id)
	if run.NodeParams["Executing"] == "" {
		t.Fatalf("入参覆盖未落 run 投影: %+v", run.NodeParams)
	}
	foundEdit := false
	for _, iv := range run.Interventions {
		if iv.Kind == InterventionManualPlanEdit && strings.Contains(iv.Content, "→") && iv.Actor == "console-operator:carol" {
			foundEdit = true
		}
	}
	if !foundEdit {
		t.Fatalf("修改下一步介入点（旧值→新值）缺席: %+v", run.Interventions)
	}
	// 重派：人改入参随 spawn 载荷（节点 Params 合入——contextPassing 实体以人改后的为准）。
	out := r.ManualResume(id, "respawn", "console-operator:carol", "")
	if !out.Applied {
		t.Fatalf("respawn 未受理: %+v", out)
	}
	lastNode := sp.next(t)
	if mcSpec.Nodes[0].Params["priority"] != "low" {
		t.Fatal("override mutated workflow definition")
	}
	if lastNode.Params["priority"] != "high" || lastNode.Params["extra"] != "人工补字段" {
		t.Fatalf("重派载荷未合入人改入参: %+v", lastNode.Params)
	}
	if r.NodeParamsOf(id)["Executing"] == "" {
		t.Fatal("重派后入参覆盖丢失")
	}
}

func TestNodeParamsRestoreFromStore(t *testing.T) {
	store := newTestStore(t)
	sp := &mcSpawnCapture{}
	r := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return mcSpec }), ServiceSpawns: sp, Store: store})
	id := mcSuspendServiceRun(t, r)
	if _, _, ok := r.SetNodeParams(id, "Executing", `{"k":"v"}`, "u", ""); !ok {
		t.Fatal("SetNodeParams 未受理")
	}
	// 重启恢复（同 Store 重开落点）：入参覆盖随侧车形态恢复。
	r2 := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return mcSpec }), ServiceSpawns: sp, Store: store})
	np := r2.NodeParamsOf(id)
	if np["Executing"] != `{"k":"v"}` {
		t.Fatalf("nodeParams 未随恢复形态还原: %+v", np)
	}
}

func TestManualResumeUnknownActionAndMissingRun(t *testing.T) {
	r := NewRunLog(nil)
	if out := r.ManualResume(9999, "skip", "", ""); out.Applied {
		t.Fatal("缺席 run 被受理")
	}
	if out := r.ManualResume(1, "explode", "", ""); out.Applied {
		t.Fatal("未知动作被受理")
	}
}

// mcExecBind 共用执行绑定（Exec workflow → mc spec）。
var mcExecBind = ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/mc"}
