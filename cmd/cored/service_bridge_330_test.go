// service_bridge_330_test.go —— Executing 推进证据闸验收（issue #330 判据①：bug 类修复链的
// developer-system develop 会话必须以 diff/commit 产出回执为推进条件；零证据不翻相位）。
//
// 两个锚：①零 commit 完成回执 → run 保持 service 挂起（不续行不翻相位）+ exec-evidence-gap
// 轨迹行（[zero-commit-gap] 词形随轨迹可见）；②commit 佐证在册（RecordCommits 挂入）→
// 正常续行（service-resume，下拍机械 advance 翻相位）。
package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// devSpecs330 对象 spec 投影桩：builtin-devops-core 带 developer-system develop 节点。
type devSpecs330 struct{}

func (devSpecs330) ResolveSpec(name string) workflow.SpecView {
	if name != "builtin-devops-core" {
		return workflow.SpecView{}
	}
	return workflow.SpecView{
		Phases: []string{"Idle", "Executing", "Verifying", "Reporting", "Feedback"},
		Nodes: []workflow.NodeView{
			{Name: "developer-system", Phase: "Executing", Unit: "service", Service: "developer-system", Op: "develop"},
		},
	}
}

// seedSuspendedDevRun330 种一条 service 挂起的 bug 修复子链 run（store 恢复路径——生产同源）。
func seedSuspendedDevRun330(t *testing.T, run int64) *workflow.RunLog {
	t.Helper()
	store, err := runtimestore.Open("memory", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	phases, _ := json.Marshal([]string{"Idle", "Executing", "Verifying", "Reporting", "Feedback"})
	spec, _ := json.Marshal(map[string]string{"suspendWhy": workflow.SuspendService})
	if err := store.AppendRun(runtimestore.RunRow{
		Run: run, Workflow: "builtin-devops-core", SpecSource: "object",
		PhasesJSON: string(phases), Phase: "Executing",
		Status: workflow.RunSuspended, SpecJSON: string(spec),
		Involved: "Repository/example/repo#318",
		StartedAt: time.Now().UTC().Format(time.RFC3339Nano), HistoryJSON: "[]",
	}); err != nil {
		t.Fatal(err)
	}
	runs := workflow.NewRunLog(&workflow.RunOptions{Store: store, Specs: devSpecs330{}})
	st := runs.State()
	if len(st.Runs) != 1 || st.Runs[0].SuspendWhy != workflow.SuspendService || len(st.Runs[0].Nodes) == 0 {
		t.Fatalf("子链 run 种子不符（挂起态+节点投影）: %+v", st.Runs)
	}
	return runs
}

// 判据①主锚：零 commit 完成回执 → 不续行不翻相位，挂起等真写码证据（#79/#299 超时闸兜底）。
func TestExecutingEvidenceGateHoldsZeroCommit330(t *testing.T) {
	t.Setenv("CORE_SYSTEM_DEV_ROOT", t.TempDir()) // 空开发根=分支零 commit 可提取
	runs := seedSuspendedDevRun330(t, 77)
	spawns := workflow.NewServiceSpawnLog(nil)
	b := &serviceSpawnBridge{spawns: spawns, runs: runs, logf: func(string, ...any) {}}
	if rec := spawns.Dispatch(workflow.ServiceSpawnRecord{
		Run: 77, Workflow: "builtin-devops-core", Node: "developer-system",
		Phase: "Executing", Service: "developer-system", Op: "develop", Status: workflow.SpawnSpawned,
	}); rec.Seq == 0 {
		t.Fatal("拉起投影受理失败")
	}
	b.ServiceSignal(workflow.TriggerRecord{
		Type: workflow.SignalServiceDone, Involved: "Workflow/global/builtin-devops-core",
		TargetRun: 77, ReceivedAt: time.Now(),
	})
	// 拉起投影翻 completed（会话确实结束），但 run 保持挂起不续行。
	st := spawns.State()
	if st.Records[0].Status != workflow.SpawnCompleted {
		t.Fatalf("拉起投影应翻 completed，得 %q", st.Records[0].Status)
	}
	r := runs.State().Runs[0]
	if r.Status != workflow.RunSuspended || r.SuspendWhy != workflow.SuspendService || r.Phase != "Executing" {
		t.Fatalf("零 commit 回执不得续行翻相位，得 {phase=%s status=%s why=%s}", r.Phase, r.Status, r.SuspendWhy)
	}
	found := false
	for _, h := range r.History {
		if h.On == "exec-evidence-gap" && strings.Contains(h.Note, "[zero-commit-gap]") {
			found = true
		}
	}
	if !found {
		t.Fatalf("应落 exec-evidence-gap 轨迹行（[zero-commit-gap] 词形）: %+v", r.History)
	}
}

// 判据①对照：commit 佐证在册 → 正常续行（下拍机械 advance 沿表翻相位）。
func TestExecutingEvidenceGateResumesWithCommits330(t *testing.T) {
	t.Setenv("CORE_SYSTEM_DEV_ROOT", t.TempDir())
	runs := seedSuspendedDevRun330(t, 78)
	spawns := workflow.NewServiceSpawnLog(nil)
	b := &serviceSpawnBridge{spawns: spawns, runs: runs, logf: func(string, ...any) {}}
	if rec := spawns.Dispatch(workflow.ServiceSpawnRecord{
		Run: 78, Workflow: "builtin-devops-core", Node: "developer-system",
		Phase: "Executing", Service: "developer-system", Op: "develop", Status: workflow.SpawnSpawned,
	}); rec.Seq == 0 {
		t.Fatal("拉起投影受理失败")
	}
	// service 桥会话完成提取分支 commit 后挂入（service_bridge.go RecordCommits 同口径）。
	if !runs.RecordCommits(78, []workflow.RunCommitRef{{SHA: "feed330c0de", Message: "fix(#318): 真修"}}) {
		t.Fatal("commit 登记失败")
	}
	b.ServiceSignal(workflow.TriggerRecord{
		Type: workflow.SignalServiceDone, Involved: "Workflow/global/builtin-devops-core",
		TargetRun: 78, ReceivedAt: time.Now(),
	})
	r := runs.State().Runs[0]
	if r.Status != workflow.RunRunning {
		t.Fatalf("有 commit 佐证应正常续行（running），得 %s", r.Status)
	}
	resumed := false
	for _, h := range r.History {
		if h.On == workflow.EdgeServiceSpawnResume {
			resumed = true
		}
	}
	if !resumed {
		t.Fatalf("应落 service-resume 续行行: %+v", r.History)
	}
}
