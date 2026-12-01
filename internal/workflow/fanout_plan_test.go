// fanout_plan_test.go —— #6 批量合判计划扇出（unit=workflow + fanout:{from,key}）真接线验收：
//  1. FanoutLauncher 挂接后父 run 扇出节点挂起（fanout-spawn）并为每条计划项建子 run
//     （parentRun 锚 / sub:plan-item 入口 / 项键幂等 dedup）；
//  2. 全部子 run 终态后父 join 沿 fanout-complete 续行，子会话锚回填 SubRuns[].Session；
//  3. 子 run 在 SubRuns 回填前已终态（锁外派发竞态）时 join 不丢信号。
package workflow

import (
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const fanPlanParentDoc = `apiVersion: core/v1
kind: Workflow
metadata: {name: gh-issue-trigger, scope: global}
spec:
  phases:
    - {name: gh-issue-fetch, phase: Idle, unit: connectops}
    - {name: fanout-fixes,   phase: Planning,  unit: workflow, fanout: {from: plan, key: items}}
    - {name: merge-results,  phase: Reporting, unit: agent, executor: inner}
  transitions:
    - {from: Idle,     on: advance,         to: Planning}
    - {from: Idle,     on: "entry:GhIssueEvent", to: Planning}
    - {from: Planning, on: fanout-complete, to: Reporting}
`

const fanPlanChildDoc = `apiVersion: core/v1
kind: Workflow
metadata: {name: gh-issue-trigger-child, scope: global}
spec:
  phases:
    - Idle
    - {name: doc-apply, phase: Planning, unit: agent, executor: inner, entryEvents: [sub:plan-item]}
    - {name: developer-system, phase: Executing, unit: service, service: developer-system}
    - {name: issue-feedback, phase: Feedback, unit: connectops, connector: connectops-gh, op: issue-comment}
  transitions:
    - {from: Idle,       on: "entry:sub:plan-item", to: Planning}
    - {from: Planning,   on: advance, to: Executing}
    - {from: Executing,  on: advance, to: Feedback}
`

func fanPlanSpecs(parent, child string) DocsSpecs {
	docs := map[string]string{"gh-issue-trigger": parent, "gh-issue-trigger-child": child}
	return DocsSpecs{Lookup: func(name string) ([]byte, bool) {
		raw, ok := docs[name]
		return []byte(raw), ok
	}}
}

// signalOpsRunner 即时回执的 connectops 执行面替身（#228 起交付节点 Runner 缺席即
// fail-closed）：本组测试只验 fanout/join 语义，用回执让子 run 的 Feedback 交付节点
// 正常续行至 converged，交付面行为由 opsrun_test 专项覆盖。
type signalOpsRunner struct{ runs *RunLog }

func (s *signalOpsRunner) RunOp(run RunRecord, node NodeView) {
	s.runs.OpsSignal(run.Run, run.Workflow, "ok:"+node.Op, true, "")
}

// planLauncher 计划项（batch-judge 产物词形）执行桥替身——派发在锁外 goroutine，故读侧加锁。
type planLauncher struct {
	mu    sync.Mutex
	items []ChildRunSpec
	bound map[int64]string
}

func (l *planLauncher) LaunchChildRuns(RunRecord, NodeView) []ChildRunSpec {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]ChildRunSpec(nil), l.items...)
}

func (l *planLauncher) ChildStarted(parent, child int64, item ChildRunSpec) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.bound == nil {
		l.bound = map[int64]string{}
	}
	l.bound[child] = item.Key
}

func (l *planLauncher) bindings() map[int64]string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := map[int64]string{}
	for k, v := range l.bound {
		out[k] = v
	}
	return out
}

func fanItems() []ChildRunSpec {
	return []ChildRunSpec{
		{Key: "5", Type: "sub:plan-item", Workflow: "gh-issue-trigger-child",
			Involved: "Repository/global/core_system_workservice#5", Payload: map[string]any{"action": "fix"}},
		{Key: "6", Type: "sub:plan-item", Workflow: "gh-issue-trigger-child",
			Involved: "Repository/global/core_system_workservice#6", Payload: map[string]any{"action": "defer"}},
	}
}

func fanStartParent(t *testing.T, runs *RunLog) RunRecord {
	t.Helper()
	runs.StartRun(TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", DedupKey: "gh-issue:1", ReceivedAt: time.Now(),
		Route: "workflows/gh-issue-trigger", Involved: "Repository/global/core_system_workservice#5",
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})
	parent := runs.State().Runs[0]
	if parent.Phase != "Planning" || parent.Status != RunRunning {
		t.Fatalf("受理首步应落 Planning/running，得 %s/%s", parent.Phase, parent.Status)
	}
	return parent
}

func waitSubRuns(t *testing.T, runs *RunLog, parent int64, want int) []RunRecord {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := runs.State()
		for _, r := range st.Runs {
			if r.Run == parent && len(r.SubRuns) == want {
				return st.Runs
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("等待父 run %d 回填 %d 条子 run 超时", parent, want)
	return nil
}

// TestFanoutPlanSpawnAndJoin 主链：挂接 launcher → 每项一子 run → 全终态 join → 父续行汇聚相位。
func TestFanoutPlanSpawnAndJoin(t *testing.T) {
	launcher := &planLauncher{items: fanItems()}
	runs := NewRunLog(&RunOptions{
		Specs: fanPlanSpecs(fanPlanParentDoc, fanPlanChildDoc), FanoutLauncher: launcher,
	})
	runs.opts.ConnectOpsRunner = &signalOpsRunner{runs: runs} // 子 run Feedback 交付节点即时回执
	parent := fanStartParent(t, runs)
	runs.Advance() // 落扇出节点：挂起 + 锁外派发

	all := waitSubRuns(t, runs, parent.Run, 2)
	// 子会话锚（developer-system session）写入子 run 投影，join 时随终态上行到父 SubRuns。
	for _, child := range all {
		if child.ParentRun != parent.Run {
			continue
		}
		for i := range runs.ring {
			if runs.ring[i].Run == child.Run {
				runs.ring[i].SessionID = "sess-" + child.DedupKey
			}
		}
	}
	pr := runs.State().Runs[0]
	if pr.Status != RunSuspended || pr.SuspendWhy != SuspendFanout || pr.FanoutPlan != "plan" {
		t.Fatalf("父 run 应 fanout 挂起且记计划锚，得 %+v", pr)
	}
	spawned := false
	for _, h := range pr.History {
		if h.On == EdgeFanoutSpawn && h.To == "Planning" {
			spawned = true
		}
	}
	if !spawned {
		t.Fatalf("父 run 轨迹应含 fanout-spawn：%+v", pr.History)
	}
	children := []int64{}
	for _, c := range all {
		if c.ParentRun != parent.Run {
			continue
		}
		children = append(children, c.Run)
		if c.Type != "sub:plan-item" || c.Workflow != "gh-issue-trigger-child" {
			t.Fatalf("子 run 应按计划项入口/目标 workflow 建成：%+v", c)
		}
		if !strings.HasPrefix(c.DedupKey, "fanout:"+strconv.FormatInt(parent.Run, 10)+":") {
			t.Fatalf("子 run dedup 锚应 fanout:<父>:<项键>，得 %q", c.DedupKey)
		}
	}
	if len(children) != 2 {
		t.Fatalf("父 run 应扇出 2 条子 run，得 %v", children)
	}
	bound := launcher.bindings()
	for _, id := range children {
		if bound[id] == "" {
			t.Fatalf("子 run %d 未绑定计划项（ChildStarted 未接线）", id)
		}
	}

	joined := false
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		runs.Advance()
		st := runs.State()
		pr = st.Runs[0]
		done := true
		for _, id := range children {
			found := false
			for _, c := range st.Runs {
				if c.Run == id {
					found = c.Status == RunConverged
				}
			}
			if !found {
				done = false
			}
		}
		if done && pr.Phase == "Reporting" {
			joined = true
			break
		}
		time.Sleep(2 * time.Millisecond) // 等锁外 ops 回执 goroutine 落账
	}
	if !joined {
		t.Fatalf("全子 run 终态后父 run 应 join 续行 Reporting，得 %s/%s %+v", pr.Phase, pr.Status, pr.SubRuns)
	}
	if pr.Status != RunRunning || pr.SuspendWhy != "" {
		t.Fatalf("join 后父 run 应翻 running 且清挂起因，得 %+v", pr)
	}
	complete := false
	for _, h := range pr.History {
		if h.On == EdgeFanoutComplete {
			complete = true
		}
	}
	if !complete {
		t.Fatalf("父 run 轨迹应含 fanout-complete：%+v", pr.History)
	}
	for _, ref := range pr.SubRuns {
		if ref.Status != SubRunConverged || ref.Session == "" {
			t.Fatalf("子 run 行应带终态与会话锚，得 %+v", ref)
		}
	}
}

// earlyLauncher 模拟锁外派发竞态：子 run 在 AttachSubRuns 回填前已落终态。
type earlyLauncher struct{ runs *RunLog }

func (l *earlyLauncher) LaunchChildRuns(run RunRecord, _ NodeView) []ChildRunSpec {
	item := ChildRunSpec{Key: "early", Type: "sub:plan-item", Workflow: "gh-issue-trigger-child",
		Involved: "Repository/global/core_system_workservice#9"}
	id, ok := l.runs.StartChildRun(run, item)
	if !ok {
		return nil
	}
	// #228：交付节点 Runner 挂接后回执经锁外 goroutine 落账——轮询至子 run 终态，
	// 保持「早于父 SubRuns 回填已终态」的竞态前提。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, c := range l.runs.State().Runs {
			if c.Run == id && (c.Status == RunConverged || c.Status == RunFailed) {
				return []ChildRunSpec{item}
			}
		}
		l.runs.Advance()
		time.Sleep(2 * time.Millisecond)
	}
	return []ChildRunSpec{item}
}

// TestFanoutLateAttachDoesNotLoseJoin 早终态竞态：信号先到、回填后到，父 join 仍须续行。
func TestFanoutLateAttachDoesNotLoseJoin(t *testing.T) {
	runs := NewRunLog(&RunOptions{Specs: fanPlanSpecs(fanPlanParentDoc, fanPlanChildDoc)})
	runs.opts.ConnectOpsRunner = &signalOpsRunner{runs: runs} // 子 run Feedback 交付节点即时回执
	launcher := &earlyLauncher{runs: runs}
	runs.opts.FanoutLauncher = launcher // 构造后注入（launcher 需 runs 解环，同 cored 装配序）
	parent := fanStartParent(t, runs)
	runs.Advance()
	all := waitSubRuns(t, runs, parent.Run, 1)
	pr := runs.State().Runs[0]
	if pr.Status != RunRunning || pr.Phase != "Reporting" {
		t.Fatalf("子 run 早终态后回填应同拍完成 join，得 %s/%s %+v", pr.Phase, pr.Status, pr.SubRuns)
	}
	if len(all) < 2 || all[1].Status != RunConverged {
		t.Fatalf("提前终态的子 run 应在账 converged：%+v", all)
	}
}
