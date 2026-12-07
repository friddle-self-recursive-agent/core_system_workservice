// servicegate330_test.go —— service 停留门回归（#330 根因收口）：unit=service 节点经审批边
// （ApprovalGranted——judge 自判放行/人批 ResumeSignal）到达时不走 landAfterAdvanceLocked，
// 既有行为=下一拍 advance 把 service 节点机械跳过（run 28425 活体：developer-system develop
// 从未派发，Exec 相位 30s 空翻 Verifying 只拉起 verify，零 diff 零 commit）。本测钉：
// ①恢复落 service 相位 → 停留门挂起+派发 developer 节点（不再机械跳过）；
// ②会话完成续行回本相位 → 门放行沿表 advance（History 防重，零重复派发）。
package workflow

import (
	"testing"
	"time"
)

// svcGateSpec 表：Idle→Analyzing→AwaitingApproval→Executing(service)→Verifying(service)。
// 两相位均 unit=service（developer-system develop / verify acceptance 词形——与
// builtin-devops-core 同构的最小投影）。
var svcGateSpec = SpecView{
	Phases: []string{"Idle", "Analyzing", "Planning", "AwaitingApproval", "Executing", "Verifying", "Reporting"},
	Transitions: []TransitionRow{
		{From: "Idle", On: EdgeAdvance, To: "Analyzing"},
		{From: "Analyzing", On: EdgeAdvance, To: "Planning"},
		{From: "Planning", On: EdgeAdvance, To: "AwaitingApproval"},
		{From: "AwaitingApproval", On: EdgeAdvance, To: "Executing"},
		{From: "AwaitingApproval", On: SignalResume, To: "Executing"},
		{From: "Executing", On: EdgeAdvance, To: "Verifying"},
		{From: "Verifying", On: EdgeAdvance, To: "Reporting"},
	},
	Nodes: []NodeView{
		{Name: "developer-system", Phase: "Executing", Unit: "service", Service: "developer-system", Op: "develop"},
		{Name: "verify", Phase: "Verifying", Unit: "service", Service: "developer-system", Op: "acceptance"},
	},
}

type svcGateSpawner struct {
	spawns []NodeView
}

func (s *svcGateSpawner) SpawnFromRun(run RunRecord, node NodeView) {
	s.spawns = append(s.spawns, node)
}

func svcGateRuns(sp ServiceSpawner) *RunLog {
	return NewRunLog(&RunOptions{
		Specs:         SpecFunc(func(string) SpecView { return svcGateSpec }),
		ServiceSpawns: sp,
	})
}

func svcGateStart(t *testing.T, runs *RunLog) {
	t.Helper()
	runs.StartRun(TriggerRecord{
		Seq: 1, EventID: "ev-svcgate", Type: "ReconcileTick", DedupKey: "svcgate:1",
		ReceivedAt: time.Now(), Route: "workflows/svcgate", Owner: "global",
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "svcgate"})
}

// TestServiceGateSpawnsDeveloperAfterApprovalEdge 恢复边落 Executing：下一拍不得机械跳过
// developer-system——停留门挂起+派发；再拍零动作（挂起面等待会话）。
func TestServiceGateSpawnsDeveloperAfterApprovalEdge(t *testing.T) {
	sp := &svcGateSpawner{}
	runs := svcGateRuns(sp)
	svcGateStart(t, runs)
	// 推进到闸锚挂起（Analyzing→Planning→AwaitingApproval 三拍；闸锚拍挂起）。
	for i := 0; i < 3; i++ {
		runs.Advance()
	}
	r := runAt(runs, 0)
	if r.Phase != string(AwaitingApproval) || r.Status != RunSuspended {
		t.Fatalf("应挂起在闸锚: {phase=%s, status=%s}", r.Phase, r.Status)
	}
	// judge 自判放行/人批（ApprovalGranted）→ 续行落 Executing（running——不走 landAfter）。
	runs.ResumeSignal(TriggerRecord{
		Seq: 2, EventID: "ev-grant-svcgate", Type: SignalResume, Involved: "Workflow/global/svcgate",
		ReceivedAt: time.Now(),
	})
	r = runAt(runs, 0)
	if r.Phase != string(Executing) || r.Status != RunRunning {
		t.Fatalf("批准恢复应 {Executing, running}: {phase=%s, status=%s}", r.Phase, r.Status)
	}
	// 下一拍：service 停留门补 landing——挂起+派发 developer-system（既有行为=机械跳到 Verifying）。
	// （停留门与 fanout/inner 门同口径：补 landing 不计迁移数——返回 0。）
	if n := runs.Advance(); n != 0 {
		t.Fatalf("停留门拍补 landing 不计迁移数，得 %d", n)
	}
	r = runAt(runs, 0)
	if r.Phase != string(Executing) || r.Status != RunSuspended || r.SuspendWhy != SuspendService {
		t.Fatalf("developer-system 应被停留门挂起: {phase=%s, status=%s, why=%s}", r.Phase, r.Status, r.SuspendWhy)
	}
	if len(sp.spawns) != 1 || sp.spawns[0].Name != "developer-system" || sp.spawns[0].Op != "develop" {
		t.Fatalf("应派发 developer-system develop，得 %+v", sp.spawns)
	}
	// 再拍零动作：挂起面等待会话回执（不机械 advance、不重复派发）。
	if n := runs.Advance(); n != 0 {
		t.Fatalf("挂起面应零动作，得 %d", n)
	}
	if len(sp.spawns) != 1 {
		t.Fatalf("停留门应防重派发，得 %+v", sp.spawns)
	}
	// 会话完成续行 → 门放行沿表 advance 落 Verifying（verify 节点经 landAfter 正常挂起+派发）。
	runs.ServiceSignal(TriggerRecord{
		Seq: 3, EventID: "ev-done-svcgate", Type: SignalServiceDone, Involved: "Workflow/global/svcgate",
		ReceivedAt: time.Now(),
	}, "pid:svcgate-develop")
	if n := runs.Advance(); n != 1 {
		t.Fatalf("续行拍应推进 1 步，得 %d", n)
	}
	r = runAt(runs, 0)
	if r.Phase != string(Verifying) || r.Status != RunSuspended {
		t.Fatalf("续行后应落 Verifying 挂起: {phase=%s, status=%s}", r.Phase, r.Status)
	}
	if len(sp.spawns) != 2 || sp.spawns[1].Name != "verify" || sp.spawns[1].Op != "acceptance" {
		t.Fatalf("verify 应经落点派发，得 %+v", sp.spawns)
	}
}

// TestServiceGateInertWithoutSpawner ServiceSpawns 缺席=零翻转（停留门不作用——既有行为面）。
func TestServiceGateInertWithoutSpawner(t *testing.T) {
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return svcGateSpec })})
	svcGateStart(t, runs)
	for i := 0; i < 3; i++ {
		runs.Advance()
	}
	runs.ResumeSignal(TriggerRecord{
		Seq: 2, EventID: "ev-grant-inert", Type: SignalResume, Involved: "Workflow/global/svcgate",
		ReceivedAt: time.Now(),
	})
	// 无 Spawner：既有行为=机械跳过 service 节点（#174 词形只在落点判——驻留面零动作放行）。
	n := runs.Advance()
	r := runAt(runs, 0)
	if r.Status == RunSuspended && r.SuspendWhy == SuspendService {
		t.Fatalf("无 Spawner 时停留门不应作用（零翻转）: {phase=%s, status=%s}", r.Phase, r.Status)
	}
	if n < 0 {
		t.Fatalf("非法推进计数 %d", n)
	}
}
