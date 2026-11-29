// run_signal_session_test.go —— #5 执行面红线：service 会话完成回执须把真 sessionId
// 回填到 run 投影（GET /v1/workflows/runs 的 sessionId 不再恒空），并对子链宿主事件
// involved=Repository/<repo>#<N>（无 Workflow 锚但有 run 定向锚）做兼容续行。
package workflow

import (
	"testing"
	"time"
)

var sessionSpec = SpecView{
	Phases: []string{"Idle", "Executing", "Feedback"},
	Transitions: []TransitionRow{
		{From: "Idle", On: "advance", To: "Executing"},
		{From: "Executing", On: "advance", To: "Feedback"},
	},
	Nodes: []NodeView{
		{Name: "developer-system", Phase: "Executing", Unit: "service", Service: "developer-system", Op: "develop"},
	},
}

func newServiceSuspendedRun(t *testing.T) (*RunLog, RunRecord) {
	t.Helper()
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return sessionSpec }), ServiceSpawns: &fakeSpawner{}})
	runs.StartRun(serviceRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"})
	last := runs.State().Runs[len(runs.State().Runs)-1]
	if last.Status != RunSuspended || last.SuspendWhy != SuspendService {
		t.Fatalf("service 节点应落挂起，得 %s/%s", last.Status, last.SuspendWhy)
	}
	return runs, last
}

func TestServiceSignalBackfillsRunSessionID(t *testing.T) {
	runs, last := newServiceSuspendedRun(t)
	runs.ServiceSignal(TriggerRecord{
		Type: SignalServiceDone, Involved: "Workflow/global/dev-loop", TargetRun: last.Run,
		At: time.Now(), ReceivedAt: time.Now(),
	}, "sess-develop-42")
	st := runs.State()
	got := st.Runs[len(st.Runs)-1]
	if got.SessionID != "sess-develop-42" {
		t.Fatalf("run.sessionId 应回填真会话锚，得 %q", got.SessionID)
	}
	found := false
	for _, h := range got.History {
		if h.On == EdgeServiceSpawnResume && h.SessionID == "sess-develop-42" {
			found = true
		}
	}
	if !found {
		t.Fatalf("续行 history 行应带同一会话锚：%+v", got.History)
	}
	runs.Advance()
	got = runs.State().Runs[len(runs.State().Runs)-1]
	if got.SessionID != "sess-develop-42" {
		t.Fatalf("续行后会话锚不得丢失，得 %q", got.SessionID)
	}
}

func TestServiceSignalChildInvolvedByTargetRun(t *testing.T) {
	runs, last := newServiceSuspendedRun(t)
	// 子链 session 完成事件的 involved 原样回传 spawn 载荷（Repository/global/<repo>#<N>），
	// 无 Workflow 锚；run 序号锚仍在，不应因此永久挂起。
	runs.ServiceSignal(TriggerRecord{
		Type: SignalServiceDone, Involved: "Repository/global/core_system_workservice#41", TargetRun: last.Run,
		At: time.Now(), ReceivedAt: time.Now(),
	}, "sess-child-7")
	got := runs.State().Runs[len(runs.State().Runs)-1]
	if got.Status != RunRunning || got.SessionID != "sess-child-7" {
		t.Fatalf("带 run 锚的子链完成事件应续行并回填会话，得 %s/%q", got.Status, got.SessionID)
	}
	// 无锚又无 run 序号=零作用（防御面不动）。
	runs2, _ := newServiceSuspendedRun(t)
	runs2.ServiceSignal(TriggerRecord{Type: SignalServiceDone, Involved: "Repository/global/r#1"}, "sess-x")
	got2 := runs2.State().Runs[len(runs2.State().Runs)-1]
	if got2.Status != RunSuspended || got2.SessionID != "" {
		t.Fatalf("无锚无定向 run 的完成信号应零作用，得 %s/%q", got2.Status, got2.SessionID)
	}
}
