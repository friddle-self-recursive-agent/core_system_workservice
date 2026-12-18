// fanout_nested265_test.go —— issue #265：fanout-spawn 后嵌套子 run 不入库断点修复验收。
//
// 两面：
//  1. 入库断言：嵌套/派发 spawn 后子 run 行在挂接 Store 可 list（parentRun 锚在行上，
//     父 run SubRuns 随写穿透入库）——启动恢复 loadRunRows 读得到子流程；
//  2. 重启恢复：同一 Store 重建 RunLog 后子 run 行仍可 list、父子流程关系完整；
//  3. 断点补面：子 run 受理被拒（StartReason*）不再静默——父 run 升级挂起
//     （blocked-with-cause=fanout-deferred 形态 + OnEscalate 上报）。
package workflow

import (
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
)

// waitChild 等嵌套派发 goroutine 建成子 run（锁外派发——轮询不持锁）。
func waitChild265(t *testing.T, runs *RunLog, want int) []RunRecord {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := runs.State()
		if len(st.Runs) >= want {
			return st.Runs
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("子 run 未建成（want %d runs）", want)
	return nil
}

// listRuns265 store 读面（与启动恢复 loadRunRows 同口面）。
func listRuns265(t *testing.T, s runtimestore.Store) []runtimestore.RunRow {
	t.Helper()
	rows, err := s.ListRuns(1000, 0)
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	return rows
}

// TestNestedChildPersisted265AndRestart 入库断言 + 重启恢复：嵌套 spawn 后子 run 行在
// store 可 list（parentRun 锚随行），进程重建（NewRunLog 同 Store）后子流程不丢——重启后
// 子 run 续行推进仍能 join 父 run。
func TestNestedChildPersisted265AndRestart(t *testing.T) {
	store, err := runtimestore.Open("sqlite", "")
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	defer store.Close()
	runs := NewRunLog(&RunOptions{Specs: nestedSpecs(), Store: store})
	runs.StartRun(TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", DedupKey: "gh:265", ReceivedAt: time.Now(),
		Route: "workflows/gh-issue-trigger", Owner: "core",
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})
	runs.Advance() // 驻留命中嵌套节点：挂起 + 锁外派发
	st := waitChild265(t, runs, 2)
	parent, child := st[0], st[1]
	if child.ParentRun != parent.Run {
		t.Fatalf("子 run parentRun 应=%d，得 %d", parent.Run, child.ParentRun)
	}

	// 入库断言①：子 run 行在 store 可 list，parentRun 锚随行。
	rows := listRuns265(t, store)
	var childRow, parentRow *runtimestore.RunRow
	for i := range rows {
		if rows[i].Run == child.Run && runFromRow(rows[i]).ParentRun == parent.Run {
			childRow = &rows[i]
		}
		if rows[i].Run == parent.Run {
			parentRow = &rows[i]
		}
	}
	if childRow == nil {
		t.Fatalf("嵌套子 run %d 行未入库（#265 断点复现）", child.Run)
	}
	if parentRow == nil {
		t.Fatalf("父 run %d 行未入库", parent.Run)
	}

	// 重启恢复：同 Store 重建 RunLog——子/父行均可恢复，父子流程关系在。
	reborn := NewRunLog(&RunOptions{Specs: nestedSpecs(), Store: store})
	st2 := reborn.State()
	var rparent, rchild *RunRecord
	for i := range st2.Runs {
		rc, pc := st2.Runs[i], st2.Runs[i]
		if rc.Run == child.Run {
			rchild = &rc
		}
		if pc.Run == parent.Run {
			rparent = &pc
		}
	}
	if rparent == nil || rchild == nil {
		t.Fatalf("重启恢复后父子记录缺失：parent=%v child=%v", rparent != nil, rchild != nil)
	}
	if rchild.ParentRun != parent.Run {
		t.Fatalf("重启后子 run parentRun 锚应保留，得 %d", rchild.ParentRun)
	}
	if len(rparent.SubRuns) != 1 || rparent.SubRuns[0].Run != child.Run {
		t.Fatalf("重启后父 run SubRuns 应回填子 run %d: %+v", child.Run, rparent.SubRuns)
	}

	// 重启后子流程可续：子 run 推进至 converged → 通知父 run join（fanout-complete 续行）。
	for i := 0; i < 10; i++ {
		reborn.Advance()
		if idx := index265(reborn, child.Run); idx >= 0 && reborn.State().Runs[idx].Status == RunConverged {
			break
		}
	}
	st3 := reborn.State()
	rchild2 := st3.Runs[index265(reborn, child.Run)]
	if rchild2.Status != RunConverged {
		t.Fatalf("重启后子 run 应可续行至 converged: %+v", rchild2)
	}
	rp := reborn.State().Runs[index265(reborn, parent.Run)]
	if rp.Status != RunRunning || rp.Phase != "Reporting" {
		t.Fatalf("重启后子流程 join 应续行父 run Reporting/running: %+v", rp)
	}
}

// index265 run 序号 → 环内下标（测试辅助）。
func index265(runs *RunLog, id int64) int {
	st := runs.State()
	for i := range st.Runs {
		if st.Runs[i].Run == id {
			return i
		}
	}
	return -1
}

// disabledChildRules 开关判定面：developer-loop 锚 enabled=false（子 run 受理被拒形态）。
type disabledChildRules struct{}

func (disabledChildRules) Enabled(name string) (bool, bool) {
	return false, name == "core-system-developer-loop"
}

// TestNestedChildRejected265Escalates 子 run 受理被拒（enabled=false 锚拦阻）不再静默：
// 此前 StartChildRun 失败=静默 return，父 run join 永挂零留痕（run 25170-25237 实证的
// 断点形态）。现升级挂起：SuspendWhy=escalate、blocked-with-cause 含 fanout-deferred +
// 受理拒绝词、OnEscalate 上报，且 store 不留孤儿子 run 行。
func TestNestedChildRejected265Escalates(t *testing.T) {
	store, err := runtimestore.Open("sqlite", "")
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	defer store.Close()
	got := make(chan string, 1)
	runs := NewRunLog(&RunOptions{
		Specs: nestedSpecs(), Store: store,
		EnabledRules: disabledChildRules{},
		OnEscalate:   func(run RunRecord, reason, target, notify string) { got <- reason },
	})
	runs.StartRun(TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", DedupKey: "gh:265b", ReceivedAt: time.Now(),
		Route: "workflows/gh-issue-trigger", Owner: "core",
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})
	runs.Advance() // 嵌套挂起 + 锁外派发（子 run 受理将被开关闸拒绝）

	select {
	case reason := <-got:
		if !strings.Contains(reason, "fanout-deferred") || !strings.Contains(reason, StartReasonDisabled) {
			t.Fatalf("升级原因应含 fanout-deferred + 拒绝词 %q，得 %q", StartReasonDisabled, reason)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("子 run 受理被拒未升级上报（静默断点仍在）")
	}
	pr := runs.State().Runs[0]
	if pr.Status != RunSuspended || pr.SuspendWhy != SuspendEscalate || Phase(pr.Phase) != Paused {
		t.Fatalf("父 run 应升级挂起: {status=%s why=%s phase=%s}", pr.Status, pr.SuspendWhy, pr.Phase)
	}
	if len(pr.SubRuns) != 0 {
		t.Fatalf("被拒场景不应有子 run 行: %+v", pr.SubRuns)
	}
	for _, row := range listRuns265(t, store) {
		if runFromRow(row).ParentRun == pr.Run {
			t.Fatalf("被拒场景不应落子 run 行：store 有 parentRun=%d 行 %d", pr.Run, row.Run)
		}
	}
}

// fanLauncher265 返回单计划项的最小 launcher（读计划面桩）。
type fanLauncher265 struct{}

func (fanLauncher265) LaunchChildRuns(run RunRecord, node NodeView) []ChildRunSpec {
	return []ChildRunSpec{{Key: "265", Workflow: "core-system-developer-loop"}}
}

// TestFanoutChildRejected265Escalates fanout 路径同断点补面：子 run 全部受理失败=父 run
// 升级挂起（fanout-deferred 原因）。
func TestFanoutChildRejected265Escalates(t *testing.T) {
	got := make(chan string, 1)
	runs := NewRunLog(&RunOptions{
		EnabledRules:   disabledChildRules{},
		FanoutLauncher: fanLauncher265{},
		OnEscalate:     func(run RunRecord, reason, target, notify string) { got <- reason },
	})
	runs.mu.Lock()
	runs.ring = []RunRecord{{
		Run: 7, Workflow: "gh-issue-trigger",
		Phases:      []string{"Idle", "Planning", "Reporting"},
		Transitions: []TransitionRow{{From: "Planning", On: EdgeFanoutComplete, To: "Reporting"}},
		Phase:       "Planning", Status: RunSuspended, SuspendWhy: SuspendFanout,
		Nodes:     []NodeView{{Name: "subdev", Unit: "workflow", Fanout: &FanoutView{From: "plan", Key: "items"}}},
		StartedAt: time.Now(),
	}}
	runs.mu.Unlock()
	runs.dispatchFanout(spawnReq{kind: spawnKindFanout, run: runs.State().Runs[0],
		node: runs.State().Runs[0].Nodes[0]})
	select {
	case reason := <-got:
		if !strings.Contains(reason, "fanout-deferred") || !strings.Contains(reason, StartReasonDisabled) {
			t.Fatalf("升级原因应含 fanout-deferred + 拒绝词: %q", reason)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("fanout 子 run 全部受理失败未升级上报")
	}
	pr := runs.State().Runs[0]
	if pr.Status != RunSuspended || pr.SuspendWhy != SuspendEscalate || len(pr.SubRuns) != 0 {
		t.Fatalf("父 run 应升级挂起且无子 run 回填: %+v", pr)
	}
}

func TestFanoutWaitsForRateWindow(t *testing.T) {
	r := NewRunLog(&RunOptions{Specs: nestedSpecs()})
	r.StartRun(TriggerRecord{Seq: 1, Type: "GhIssueEvent", DedupKey: "rate", ReceivedAt: time.Now(), Route: "workflows/gh-issue-trigger", Owner: "core"}, ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})
	cfg := r.governance()
	r.prodMu.Lock()
	r.prodWindow = make([]time.Time, cfg.RunRateMax)
	expiry := time.Now().Add(80 * time.Millisecond)
	for i := range r.prodWindow {
		r.prodWindow[i] = expiry.Add(-cfg.RunRateWindow)
	}
	r.prodMu.Unlock()
	r.Advance()
	st := waitChild265(t, r, 2)
	if time.Now().Before(expiry) || len(st) != 2 || st[1].ParentRun != st[0].Run {
		t.Fatalf("unexpected child admission after throttle: %+v", st)
	}
}
