// run_signal_verify291_test.go —— #291 根因⑥回归：blocked 子链不再白跑 verify 会话——
// 上游回执 Decision=blocked 且落点为 verify 族 service 节点时，verify 短路落账（Verify
// 判定投影+history 注记+显式失败终态），不派发 verify 会话。
package workflow

import (
	"strings"
	"testing"
	"time"
)

var verifyChainSpec = SpecView{
	Phases: []string{"Idle", "Executing", "Verifying", "Reporting"},
	Transitions: []TransitionRow{
		{From: "Idle", On: "advance", To: "Executing"},
		{From: "Executing", On: "blocked", To: "Verifying"},
		{From: "Executing", On: "advance", To: "Verifying"},
		{From: "Verifying", On: "advance", To: "Reporting"},
	},
	Nodes: []NodeView{
		{Name: "developer-system", Phase: "Executing", Unit: "service", Service: "developer-system", Op: "develop"},
		{Name: "verifier", Phase: "Verifying", Unit: "service", Service: "verifier", Op: "verify"},
	},
}

func newVerifyChainRun(t *testing.T) (*RunLog, RunRecord) {
	t.Helper()
	sp := &fakeSpawner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return verifyChainSpec }), ServiceSpawns: sp})
	runs.StartRun(serviceRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"})
	last := runs.State().Runs[len(runs.State().Runs)-1]
	if last.Status != RunSuspended {
		t.Fatalf("develop 节点应挂起，得 %s/%s", last.Status, last.SuspendWhy)
	}
	return runs, last
}

func TestVerifyShortCircuitOnBlockedUpstream(t *testing.T) {
	sp := &fakeSpawner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return verifyChainSpec }), ServiceSpawns: sp})
	runs.StartRun(serviceRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"})
	last := runs.State().Runs[len(runs.State().Runs)-1]
	before := len(sp.seen)
	// 上游 develop 会话回执 blocked——沿 blocked 边落 Verifying（verify service 节点）。
	runs.ServiceSignal(TriggerRecord{
		Type: SignalServiceDone, Involved: "Workflow/global/dev-loop", TargetRun: last.Run,
		Decision: "blocked", At: time.Now(), ReceivedAt: time.Now(),
	}, "sess-develop-1")
	got := runs.State().Runs[len(runs.State().Runs)-1]
	if got.Status != RunFailed {
		t.Fatalf("上游 blocked 的 verify 短路应显式失败终态，得 %s", got.Status)
	}
	if got.Verify == nil || !strings.Contains(got.Verify.Note, "上游 blocked 无产物可验") {
		t.Fatalf("Verify 判定投影应落「上游 blocked 无产物可验」: %+v", got.Verify)
	}
	short := false
	for _, h := range got.History {
		if h.On == "verify-short-circuit" && strings.Contains(h.Note, "#291 根因⑥") {
			short = true
		}
	}
	if !short {
		t.Fatalf("history 应落 verify 短路注记: %+v", got.History)
	}
	if len(sp.seen) != before {
		t.Fatalf("不得派发 verify 会话（白跑）: 派发数 %d → %d", before, len(sp.seen))
	}
}

func TestVerifyShortCircuitNotOnDoneUpstream(t *testing.T) {
	// 上游 done（advance 边）=既有行为面零翻转——verify 节点照常挂起派发。
	runs, last := newVerifyChainRun(t)
	runs.ServiceSignal(TriggerRecord{
		Type: SignalServiceDone, Involved: "Workflow/global/dev-loop", TargetRun: last.Run,
		At: time.Now(), ReceivedAt: time.Now(),
	}, "sess-develop-2")
	runs.Advance() // 机械 advance 兜底迁移（无判断词=纯续行，下拍沿表走）
	got := runs.State().Runs[len(runs.State().Runs)-1]
	if got.Status != RunSuspended || got.SuspendWhy != SuspendService || got.Phase != "Verifying" {
		t.Fatalf("done 上游应照常落 verify 挂起，得 %s/%s/%s", got.Phase, got.Status, got.SuspendWhy)
	}
	if got.Verify != nil {
		t.Fatalf("非 blocked 上游不落短路投影: %+v", got.Verify)
	}
}
