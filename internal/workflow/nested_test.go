// nested_test.go —— 内置默认对齐 gh-issue-trigger（判断分叉 release 边）+ 子 workflow 内联引用
// 嵌套 run（2026-11-29 用户裁决 / workflow.md §1.4+§9c.2）验收：
//  1. developer-loop 声明表 Verifying 判断分叉（advance=跳过发版→Reporting / release=批完成→Deploying）；
//  2. unit=workflow, workflow:<name>, entryNode:<node> 落点=单实例嵌套 run（parentRun 锚回填，
//     子 run 终态 join 后父 run 沿 fanout-complete 续行）；
//  3. 引用循环（A 引 B、B 引 A）Apply 静态准入拒绝且错误形态可读。
package workflow

import (
	"strings"
	"testing"
	"time"
)

func TestNestedWorkflowInheritsArchivedTrigger(t *testing.T) {
	parent := RunRecord{Run: 99, Workflow: "intake", EventID: "event-source", Involved: "Deployment/global/demo"}
	runs := NewRunLog(&RunOptions{
		Installed: func(name string, nested bool) bool { return name == "simple-task" && nested },
	})
	manual := runs.StartRunOutcome(TriggerRecord{Route: "workflows/simple-task", Source: "manual"}, ExecutorBinding{})
	if manual.Accepted || manual.Reason != "workflow-not-installed" {
		t.Fatalf("nested-only workflow accepted manual start: %+v", manual)
	}
	id, ok, why := runs.StartChildRunOutcome(parent, ChildRunSpec{
		Key: "ref-repair", Workflow: "simple-task", UseParentEvent: true,
	})
	if !ok {
		t.Fatalf("nested repair was rejected: %s", why)
	}
	child, found := runs.RunOf(id)
	if !found || child.ParentRun != parent.Run || child.EventID != parent.EventID ||
		child.Involved != parent.Involved || child.DedupKey == parent.DedupKey {
		t.Fatalf("nested repair lost provenance or its own identity: %+v", child)
	}
}

// TestDeveloperLoopReleaseFork 内置默认对齐 gh-issue-trigger：Verifying 判断分叉边查表命中。
func TestDeveloperLoopReleaseFork(t *testing.T) {
	spec := Builtin("core-system-developer-loop")
	if to, ok := spec.Can(Verifying, EdgeRelease); !ok || to != Deploying {
		t.Fatalf("Verifying/release 判断边应命中 Deploying，得 %s/%v", to, ok)
	}
	if to, ok := spec.Can(Verifying, EdgeAdvance); !ok || to != Reporting {
		t.Fatalf("Verifying/advance 默认跳过发版应命中 Reporting，得 %s/%v", to, ok)
	}
	if to, ok := spec.Can(Deploying, EdgeAdvance); !ok || to != Reporting {
		t.Fatalf("Deploying/advance 应命中 Reporting，得 %s/%v", to, ok)
	}
	// 物化的相邻 Verifying→Deploying advance 行须被判断边覆盖（否则 advance 仍发版）。
	for _, tr := range spec.Transitions {
		if tr.From == Verifying && tr.On == EdgeAdvance && tr.To == Deploying {
			t.Fatal("Verifying/advance 仍直落 Deploying——默认跳过发版未生效")
		}
	}
}

const nestedParentDoc = `apiVersion: core/v1
kind: Workflow
metadata: {name: gh-issue-trigger, scope: global}
spec:
  phases:
    - {name: fetch,   phase: Idle,      unit: agent}
    - {name: subdev,  phase: Planning,  unit: workflow, workflow: core-system-developer-loop, entryNode: doc-apply}
    - {name: merge,   phase: Reporting, unit: agent}
  transitions:
    - {from: Idle,     on: advance,         to: Planning}
    - {from: Planning, on: fanout-complete, to: Reporting}
`

// 引用目标（builtin developer-loop）文档对象——提供 entryNode=doc-apply 的 entryEvents，
// 嵌套子 run 的切入事件由引擎解析该节点得到（entry:PlanRequested → Planning）。
const nestedTargetDoc = `apiVersion: core/v1
kind: Workflow
metadata: {name: core-system-developer-loop, scope: global}
spec:
  immutableNodes: false
  phases:
    - {name: log-event,        phase: Idle,             unit: agent}
    - {name: agent-judge,      phase: Analyzing,        unit: agent}
    - {name: approval-gate,    phase: AwaitingApproval, unit: gate}
    - {name: doc-apply,        phase: Planning,         unit: agent, entryEvents: [PlanRequested]}
    - {name: developer-system, phase: Executing,        unit: agent}
    - {name: verify,           phase: Verifying,        unit: agent}
    - {name: deploy-system,    phase: Deploying,        unit: agent}
    - {name: report-archive,   phase: Reporting,        unit: agent}
`

func nestedSpecs() DocsSpecs {
	docs := map[string]string{
		"gh-issue-trigger":           nestedParentDoc,
		"core-system-developer-loop": nestedTargetDoc,
	}
	return DocsSpecs{Lookup: func(name string) ([]byte, bool) {
		raw, ok := docs[name]
		return []byte(raw), ok
	}}
}

func TestNestedWorkflowRequiresChildSuccess(t *testing.T) {
	doc := strings.Replace(nestedParentDoc, "entryNode: doc-apply}", "entryNode: doc-apply, requireChildSuccess: true}", 1)
	if err := ValidateDecl([]byte(doc), nil); err != nil {
		t.Fatal(err)
	}
	specs := DocsSpecs{Lookup: func(string) ([]byte, bool) { return []byte(doc), true }}
	view := specs.ResolveSpec("parent")
	for _, tc := range []struct {
		name        string
		childStatus string
		require     bool
		wantPhase   string
		wantStatus  string
		wantEdge    string
	}{
		{"required child fails", SubRunFailed, true, "Failed", RunFailed, EdgeFanoutFailed},
		{"required child succeeds", SubRunConverged, true, "Reporting", RunRunning, EdgeFanoutComplete},
		{"legacy join reports failed child", SubRunFailed, false, "Reporting", RunRunning, EdgeFanoutComplete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runs := NewRunLog(nil)
			nodes := append([]NodeView(nil), view.Nodes...)
			if !nodes[1].RequireChildSuccess {
				t.Fatal("the Workflow spec did not project requireChildSuccess")
			}
			nodes[1].RequireChildSuccess = tc.require
			runs.ring = []RunRecord{{Run: 1, Phase: "Planning", Nodes: nodes, Transitions: view.Transitions,
				Status: RunSuspended, SuspendWhy: SuspendFanout,
				SubRuns: []SubRunRef{{Run: 2, ItemKey: RefSafeKey("ref:subdev"), Status: SubRunSpawned}}}}
			if !runs.FanoutSignal(1, 2, tc.childStatus) {
				t.Fatal("the parent did not join its child")
			}
			parent := runs.ring[0]
			if parent.Phase != tc.wantPhase || parent.Status != tc.wantStatus || parent.History[0].On != tc.wantEdge {
				t.Fatalf("join reached %s/%s via %s", parent.Phase, parent.Status, parent.History[0].On)
			}
		})
	}
}

// TestNestedWorkflowRunParentRunJoin 落 unit=workflow 内联引用节点→单实例嵌套 run（buildin 目标）
// →parentRun 锚回填→子 run 终态 join→父 run 沿 fanout-complete 续行 Reporting。
func TestNestedWorkflowRunParentRunJoin(t *testing.T) {
	runs := NewRunLog(&RunOptions{Specs: nestedSpecs()}) // 无 FanoutLauncher：内联引用引擎原生，零依赖 launcher
	runs.StartRun(TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", DedupKey: "gh:1", ReceivedAt: time.Now(),
		Route: "workflows/gh-issue-trigger", Owner: "core",
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "gh-issue-trigger"})
	parent := runs.State().Runs[0]
	if parent.Phase != "Planning" || parent.Status != RunRunning {
		t.Fatalf("父 run 受理首步应落 Planning running: %+v", parent)
	}

	// 驻留命中=挂起+派发（历史 From==To，非相位迁移——Advance 的 advanced 计数为 0）。
	runs.Advance()
	// 嵌套派发在锁外 goroutine——轮询等子 run 建成（不 sleep 运行环）。
	var child RunRecord
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := runs.State()
		if len(st.Runs) >= 2 {
			child = st.Runs[1]
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if child.Run == 0 {
		t.Fatal("嵌套引用未建子 run（inline workflow: 形态未接线）")
	}
	if child.ParentRun != parent.Run {
		t.Fatalf("子 run parentRun 锚应回填父 run %d，得 %d", parent.Run, child.ParentRun)
	}
	if child.Workflow != "core-system-developer-loop" {
		t.Fatalf("嵌套子 run workflow 应为引用目标 developer-loop，得 %q", child.Workflow)
	}
	if child.Type != "PlanRequested" {
		t.Fatalf("entryNode=doc-apply 应解析为子 workflow 的 entry:PlanRequested 切入，得 %q", child.Type)
	}
	pr := runs.State().Runs[0]
	if pr.Status != RunSuspended || pr.SuspendWhy != SuspendFanout || len(pr.SubRuns) != 1 {
		t.Fatalf("父 run 应 join 挂起且回填 1 条子 run: %+v", pr)
	}

	// 子 run 自然推进至 converged（Verifying/advance 跳过发版直落 Reporting 收束）
	// →notifyParentLocked→fanoutSignalLocked→父 run 沿 fanout-complete 续行。
	for i := 0; i < 10; i++ {
		runs.Advance()
		if runs.State().Runs[1].Status == RunConverged {
			break // join 同轮回填父 run，及时断言（后续轮会把 Reporting 尾相位收束为 converged）
		}
	}
	st := runs.State()
	if st.Runs[1].Status != RunConverged {
		t.Fatalf("嵌套子 run 应 converged，得 %s", st.Runs[1].Status)
	}
	pr = st.Runs[0]
	if pr.Status != RunRunning || pr.Phase != "Reporting" {
		t.Fatalf("join 后父 run 应续行 Reporting/running，得 %s/%s", pr.Phase, pr.Status)
	}
	joined := false
	for _, h := range pr.History {
		if h.On == EdgeFanoutComplete {
			joined = true
		}
	}
	if !joined {
		t.Fatalf("父 run 续行轨迹应含 fanout-complete: %+v", pr.History)
	}
}

// TestWorkflowRefCycleRejected 引用图循环静态准入：自引与互引均被拒且错误形态含循环链；
// 非循环 DAG 放行；unit=workflow 仅 workflow: 引用（无 fanout）的声明不再被 ValidateDecl 拒。
func TestWorkflowRefCycleRejected(t *testing.T) {
	const aToB = `apiVersion: core/v1
kind: Workflow
metadata: {name: wf-a, scope: global}
spec:
  phases:
    - {name: start, phase: Idle,     unit: agent}
    - {name: ref,   phase: Planning, unit: workflow, workflow: wf-b, entryNode: doc-apply}
  transitions:
    - {from: Idle, on: advance, to: Planning}
`
	const bToA = `apiVersion: core/v1
kind: Workflow
metadata: {name: wf-b, scope: global}
spec:
  phases:
    - {name: start, phase: Idle,     unit: agent}
    - {name: ref,   phase: Planning, unit: workflow, workflow: wf-a, entryNode: doc-apply}
  transitions:
    - {from: Idle, on: advance, to: Planning}
`
	const bLeaf = `apiVersion: core/v1
kind: Workflow
metadata: {name: wf-b, scope: global}
spec:
  phases:
    - {name: start, phase: Idle, unit: agent}
  transitions:
    - {from: Idle, on: advance, to: Reporting}
`
	resolve := map[string]string{"wf-a": aToB, "wf-b": bToA}
	lookup := func(name string) ([]byte, bool) {
		raw, ok := resolve[name]
		return []byte(raw), ok
	}
	// 声明准入：仅 workflow: 引用（无 fanout）合法（引用面扩展）。
	if err := ValidateDecl([]byte(aToB), nil); err != nil {
		t.Fatalf("unit=workflow 内联引用声明应过语义准入: %v", err)
	}
	// 互引循环：wf-a → wf-b → wf-a 被拒，错误含可读循环链与节点名。
	err := ValidateRefCycle([]byte(aToB), lookup)
	if err == nil || !strings.Contains(err.Error(), "wf-a → wf-b → wf-a") || !strings.Contains(err.Error(), "ref") {
		t.Fatalf("互引循环应被拒且错误形态可读（含循环链+节点名），得 %v", err)
	}
	// 自引循环：wf-a → wf-a 被拒。
	selfRef := strings.Replace(aToB, "workflow: wf-b", "workflow: wf-a", 1)
	if err := ValidateRefCycle([]byte(selfRef), lookup); err == nil || !strings.Contains(err.Error(), "wf-a → wf-a") {
		t.Fatalf("自引循环应被拒且错误形态可读，得 %v", err)
	}
	// 无环 DAG：wf-a → wf-b（wf-b 无引用）放行。
	resolve["wf-b"] = bLeaf
	if err := ValidateRefCycle([]byte(aToB), lookup); err != nil {
		t.Fatalf("无环引用 DAG 应放行: %v", err)
	}
	// resolve 缺席（builtin/关断）=零翻转放行。
	if err := ValidateRefCycle([]byte(aToB), nil); err != nil {
		t.Fatalf("resolve=nil 关断应放行: %v", err)
	}
}
