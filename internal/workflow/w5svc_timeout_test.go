// w5svc_timeout_test.go —— issue #79 service 节点挂起超时收口闸验收（对齐 #27 connectops 闸词形）：
//  1. 超时→service-retry 自动重试一次（新会话）→再挂→service-timeout 失败终态+notifyParent；
//  2. 未超时零边 / 阈值可配（<=0 走缺省 20min）/ ServiceSpawns 缺席零翻转；
//  3. 幂等（终态后 advance 不再加行不重复派发不重复计数）；
//  4. 父 join 按失败如实计（不冒充完成不永久卡）；
//  5. 与 #39 retry-develop 回退不冲突（回退落 service 节点的改写行计起跑锚，互不误伤）；
//  6. 判断分叉（decision 边）回执续行后新相位独立计时，旧锚残余不误杀；
//  7. 完成回执先到=续行生效（超时闸与 ServiceSignal 竞态不误杀在途回执）；
//  8. 多 run 各自锚独立（不跨 run 误伤）。
package workflow

import (
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// w5svcDevSpec 单 service 节点表（Idle→Analyzing→Executing(service)→Reporting）——超时闸细粒度验收。
var w5svcDevSpec = SpecView{
	Phases: []string{"Idle", "Analyzing", "Executing", "Reporting"},
	Transitions: []TransitionRow{
		{From: "Idle", On: EdgeAdvance, To: "Analyzing"},
		{From: "Analyzing", On: EdgeAdvance, To: "Executing"},
		{From: "Executing", On: EdgeAdvance, To: "Reporting"},
	},
	Nodes: []NodeView{
		{Name: "judge", Phase: "Analyzing", Unit: "agent", Op: "judge-issue"},
		{Name: "developer-system", Phase: "Executing", Unit: "service", Service: "developer-system", Op: "develop"},
		{Name: "report", Phase: "Reporting", Unit: "agent", Op: "archive-report"},
	},
}

// w5svcRec run 触发记录（route=workflows/w5svc-dev）。
func w5svcRec(dedup string) TriggerRecord {
	return TriggerRecord{
		Seq: 1, EventID: dedup, Type: "ReconcileTick", DedupKey: dedup,
		At: time.Now(), ReceivedAt: time.Now(), Route: "workflows/w5svc-dev",
		Involved: "Task/global/t-1", Exec: ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"},
	}
}

// w5svcDone service 完成信号（involved 锚寻径；可选定向 TargetRun）。
func w5svcDone(run int64, decision string) TriggerRecord {
	return TriggerRecord{Type: SignalServiceDone, Involved: "Workflow/global/w5svc-dev", TargetRun: run, Decision: decision}
}

// w5svcAgeAnchor 把 run（环内下标 idx）末条起跑锚（service-spawn/service-retry/retry-develop）
// 拨老 age——与 ageOpsAnchor 同手法（测试不 sleep 主环）。
func w5svcAgeAnchor(t *testing.T, runs *RunLog, idx int, age time.Duration) {
	t.Helper()
	runs.mu.Lock()
	defer runs.mu.Unlock()
	run := &runs.ring[idx]
	for i := len(run.History) - 1; i >= 0; i-- {
		if run.History[i].On == EdgeServiceSpawn || run.History[i].On == EdgeServiceRetry || run.History[i].On == EdgeRetryDevelop {
			run.History[i].At = stampNano(time.Now().Add(-age))
			return
		}
	}
	t.Fatalf("run %d 未找到 service 起跑锚: %+v", run.Run, run.History)
}

// w5svcHistRow 取 run 的末条 on=word 轨迹行。
func w5svcHistRow(r RunRecord, word string) (HistoryRow, bool) {
	for i := len(r.History) - 1; i >= 0; i-- {
		if r.History[i].On == word {
			return r.History[i], true
		}
	}
	return HistoryRow{}, false
}

// w5svcCountRows 统计 run 轨迹内 on=word 行数（幂等断言用）。
func w5svcCountRows(r RunRecord, word string) int {
	n := 0
	for _, h := range r.History {
		if h.On == word {
			n++
		}
	}
	return n
}

// TestW5SvcSuspendTimeoutDefault20Min 缺省阈值=30min（issue #413 第 3 项：spawn 无回执
// 超时可配缺省 30min）、自动 respawn 一次（serviceMaxRetries=1）。
func TestW5SvcSuspendTimeoutDefault20Min(t *testing.T) {
	if serviceSuspendTimeout != 30*time.Minute {
		t.Fatalf("service 缺省超时阈值应 30min（#413），得 %s", serviceSuspendTimeout)
	}
	if serviceMaxRetries != 1 {
		t.Fatalf("service 超时自动重试次数应 1，得 %d", serviceMaxRetries)
	}
}

// TestW5SvcSuspendTimeoutRetryThenFail 主链路：未超时零边→超阈值重试一次→再挂失败终态（幂等）。
func TestW5SvcSuspendTimeoutRetryThenFail(t *testing.T) {
	spawner := &fakeSpawner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return w5svcDevSpec }), ServiceSpawns: spawner})
	runs.StartRun(w5svcRec("w5svc-t1"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs.Advance() // Analyzing→Executing：service 落点挂起+首次拉起
	last := runAt(runs, 0)
	if last.Status != RunSuspended || last.SuspendWhy != SuspendService {
		t.Fatalf("落点应 service 挂起，得 %s/%s/%s", last.Phase, last.Status, last.SuspendWhy)
	}
	if len(spawner.seen) != 1 {
		t.Fatalf("首次拉起应派发 1 次，得 %d", len(spawner.seen))
	}

	// 未超时（锚龄 1min < 缺省 30min）→ 零边（不重试不终态不添行）。
	w5svcAgeAnchor(t, runs, 0, time.Minute)
	runs.Advance()
	last = runAt(runs, 0)
	if last.Status != RunSuspended || last.SuspendWhy != SuspendService {
		t.Fatalf("未超时应保持挂起，得 %s/%s", last.Status, last.SuspendWhy)
	}
	if _, ok := w5svcHistRow(last, EdgeServiceRetry); ok {
		t.Fatal("未超时不应落 service-retry 行")
	}
	if _, ok := w5svcHistRow(last, EdgeServiceTimeout); ok {
		t.Fatal("未超时不应落 service-timeout 行")
	}
	if len(spawner.seen) != 1 {
		t.Fatalf("未超时不应再派发，得 %d", len(spawner.seen))
	}

	// 超阈值 → service-retry：run 保持挂起、新拉起派发（新会话）、锚重新计时。
	w5svcAgeAnchor(t, runs, 0, serviceSuspendTimeout+time.Minute)
	runs.Advance()
	last = runAt(runs, 0)
	if last.Status != RunSuspended || last.SuspendWhy != SuspendService {
		t.Fatalf("重试后应保持 service 挂起，得 %s/%s", last.Status, last.SuspendWhy)
	}
	if h, ok := w5svcHistRow(last, EdgeServiceRetry); !ok || !strings.Contains(h.Note, "respawn") {
		t.Fatalf("超时应落 service-retry 行（Note=因由），得 %+v", h)
	}
	if len(spawner.seen) != 2 {
		t.Fatalf("重试应再派发拉起（共 2 次），得 %d", len(spawner.seen))
	}
	// #413 第 3 项：自动 respawn 一等介入点留痕（auto-respawn，词形沿用 manual-respawn）。
	sawAuto := false
	for _, iv := range last.Interventions {
		if iv.Kind == InterventionAutoRespawn && iv.Actor == "workflow-engine" {
			sawAuto = true
		}
	}
	if !sawAuto {
		t.Fatalf("超时 respawn 应落 auto-respawn 介入点: %+v", last.Interventions)
	}

	// 重试后仍挂死超阈值 → service-timeout 失败终态（不再派发；SuspendWhy 清空）。
	w5svcAgeAnchor(t, runs, 0, serviceSuspendTimeout+time.Minute)
	runs.Advance()
	last = runAt(runs, 0)
	if last.Status != RunFailed || last.SuspendWhy != "" {
		t.Fatalf("重试后仍挂起应落失败终态，得 %s/%s", last.Status, last.SuspendWhy)
	}
	if h, ok := w5svcHistRow(last, EdgeServiceTimeout); !ok || !strings.Contains(h.Note, "无回执") {
		t.Fatalf("终态应落 service-timeout 行（Note=会话无回执），得 %+v", h)
	}
	if len(spawner.seen) != 2 {
		t.Fatalf("失败终态不应再派发，得 %d", len(spawner.seen))
	}
	if got := runs.State().ServiceTimedOut; got != 1 {
		t.Fatalf("ServiceTimedOut 计数应 1，得 %d", got)
	}

	// 幂等：终态后 advance 不再加行/不再派发/不再计数（单飞——#27 同口径）。
	runs.Advance()
	runs.Advance()
	last = runAt(runs, 0)
	if runs.State().ServiceTimedOut != 1 || len(spawner.seen) != 2 {
		t.Fatalf("终态后 advance 应零动作: timedOut=%d spawns=%d", runs.State().ServiceTimedOut, len(spawner.seen))
	}
	if n := w5svcCountRows(last, EdgeServiceTimeout); n != 1 {
		t.Fatalf("service-timeout 行应恰 1 条（幂等），得 %d", n)
	}
}

// TestW5SvcSuspendTimeoutCustomThresholdAndZeroFlip 阈值可配（显式正值生效；<=0 走缺省）
// + ServiceSpawns 缺席=零翻转（闸不作用）。
func TestW5SvcSuspendTimeoutCustomThresholdAndZeroFlip(t *testing.T) {
	// 显式正值收紧（1min）：70s 龄即判超时→重试（70s < 缺省 20min——证明显式值生效）。
	spawner := &fakeSpawner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return w5svcDevSpec }), ServiceSpawns: spawner, ServiceSuspendTimeout: time.Minute})
	runs.StartRun(w5svcRec("w5svc-t2a"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs.Advance()
	w5svcAgeAnchor(t, runs, 0, 70*time.Second)
	runs.Advance()
	if h, ok := w5svcHistRow(runAt(runs, 0), EdgeServiceRetry); !ok {
		t.Fatalf("显式阈值 2min 下 70s 龄应重试，轨迹末行 %+v", h)
	}

	// 负值（<=0）走缺省 20min：70s 龄不判超时。
	spawner2 := &fakeSpawner{}
	runs2 := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return w5svcDevSpec }), ServiceSpawns: spawner2, ServiceSuspendTimeout: -time.Minute})
	runs2.StartRun(w5svcRec("w5svc-t2b"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs2.Advance()
	w5svcAgeAnchor(t, runs2, 0, 70*time.Second)
	runs2.Advance()
	if _, ok := w5svcHistRow(runAt(runs2, 0), EdgeServiceRetry); ok {
		t.Fatal("阈值<=0 应走缺省 20min（70s 不判超时）")
	}
	if _, ok := w5svcHistRow(runAt(runs2, 0), EdgeServiceTimeout); ok {
		t.Fatal("阈值<=0 不应落终态行")
	}

	// ServiceSpawns 缺席（nil）=闸不作用（既有行为面零翻转——ops 闸同范式）。
	runs3 := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return w5svcDevSpec })})
	runs3.StartRun(w5svcRec("w5svc-t2c"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs3.Advance()
	runs3.mu.Lock()
	run := &runs3.ring[len(runs3.ring)-1]
	run.Status = RunSuspended
	run.SuspendWhy = SuspendService
	run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeServiceSpawn, At: stampNano(time.Now().Add(-serviceSuspendTimeout - time.Minute))})
	before := len(run.History)
	runs3.mu.Unlock()
	runs3.Advance()
	last3 := runAt(runs3, 0)
	if last3.Status != RunSuspended || last3.SuspendWhy != SuspendService || len(last3.History) != before {
		t.Fatalf("Runner 缺席=零翻转（闸不作用），得 %s/%s 行数 %d→%d", last3.Status, last3.SuspendWhy, before, len(last3.History))
	}
}

// 父/子链声明（docs 对象源）：父 Planning=unit=workflow 内联引用（engine 原生嵌套），
// 子 Analyzing→Executing(unit=service)——子 run 挂起超时后父 join 应按失败如实计。
const w5svcParentDoc = `apiVersion: core/v1
kind: Workflow
metadata: {name: w5svc-parent, scope: global}
spec:
  phases:
    - {name: kickoff, phase: Idle,      unit: agent}
    - {name: subdev,  phase: Planning,  unit: workflow, workflow: w5svc-sub, entryNode: doc-apply}
    - {name: merge,   phase: Reporting, unit: agent}
  transitions:
    - {from: Idle,     on: advance,         to: Planning}
    - {from: Planning, on: fanout-complete, to: Reporting}
`

const w5svcSubDoc = `apiVersion: core/v1
kind: Workflow
metadata: {name: w5svc-sub, scope: global}
spec:
  phases:
    - {name: log-event, phase: Idle,      unit: agent}
    - {name: warmup,    phase: Analyzing, unit: agent}
    - {name: developer-system, phase: Executing, unit: service}
  transitions:
    - {from: Idle,      on: advance, to: Analyzing}
    - {from: Analyzing, on: advance, to: Executing}
    - {from: Executing, on: advance, to: Reporting}
`

// TestW5SvcTimeoutParentJoinNotStuck 子 run service 挂起超时→失败终态→notifyParent：父 run
// 沿 fanout-complete 续行（SubRuns 行如实翻 failed——不冒充完成不永久卡 join，run253/254/262
// 父链活体口径）。
func TestW5SvcTimeoutParentJoinNotStuck(t *testing.T) {
	docs := map[string]string{"w5svc-parent": w5svcParentDoc, "w5svc-sub": w5svcSubDoc}
	specs := DocsSpecs{Lookup: func(name string) ([]byte, bool) {
		raw, ok := docs[name]
		return []byte(raw), ok
	}}
	spawner := &fakeSpawner{}
	runs := NewRunLog(&RunOptions{Specs: specs, ServiceSpawns: spawner})
	runs.StartRun(TriggerRecord{
		Seq: 1, Type: "ReconcileTick", DedupKey: "w5svc-t4", ReceivedAt: time.Now(),
		Route: "workflows/w5svc-parent", Owner: "core",
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-parent"})
	runs.Advance() // 父 Planning=内联引用：驻留门挂起+嵌套派发
	var child RunRecord
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st := runs.State(); len(st.Runs) >= 2 {
			child = st.Runs[1]
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if child.Run == 0 {
		t.Fatal("嵌套子 run 未建成")
	}
	runs.Advance() // 子 run Analyzing→Executing：service 挂起+拉起
	child = runs.State().Runs[1]
	if child.Status != RunSuspended || child.SuspendWhy != SuspendService {
		t.Fatalf("子 run 应 service 挂起，得 %s/%s/%s", child.Phase, child.Status, child.SuspendWhy)
	}

	// 子 run 超时→重试→再超→失败终态（全程父 run 保持 join 挂起）。
	w5svcAgeAnchor(t, runs, 1, serviceSuspendTimeout+time.Minute)
	runs.Advance()
	w5svcAgeAnchor(t, runs, 1, serviceSuspendTimeout+time.Minute)
	runs.Advance()
	child = runs.State().Runs[1]
	if child.Status != RunFailed {
		t.Fatalf("子 run 应失败终态，得 %s/%s", child.Status, child.SuspendWhy)
	}
	if _, ok := w5svcHistRow(child, EdgeServiceTimeout); !ok {
		t.Fatal("子 run 终态应落 service-timeout 行")
	}

	// 父 join：SubRuns 行如实翻 failed + fanout-complete 续行（不冒充完成不永久卡）。
	pr := runs.State().Runs[0]
	if pr.Status != RunRunning || pr.Phase != "Reporting" {
		t.Fatalf("父 run 应 join 后续行 Reporting/running，得 %s/%s", pr.Phase, pr.Status)
	}
	if len(pr.SubRuns) != 1 || pr.SubRuns[0].Status != SubRunFailed {
		t.Fatalf("父 run SubRuns 应如实翻 failed: %+v", pr.SubRuns)
	}
	if _, ok := w5svcHistRow(pr, EdgeFanoutComplete); !ok {
		t.Fatal("父 run 续行轨迹应含 fanout-complete")
	}
	if runs.State().ServiceTimedOut != 1 {
		t.Fatalf("ServiceTimedOut 计数应 1，得 %d", runs.State().ServiceTimedOut)
	}
}

// TestW5SvcTimeoutNotConflicWithRetryDevelop 与 #39 retry-develop 不冲突：验收失败打回
// developer-system（service 节点）——回退落点正常挂起+重修拉起；改写后的 retry-develop 行
// 计起跑锚（计时连续不误杀不漏判）；重试与完成回执互不干扰；全程零超时终态。
func TestW5SvcTimeoutNotConflicWithRetryDevelop(t *testing.T) {
	spec := SpecView{
		Phases: []string{"Idle", "Analyzing", "Executing", "Verifying", "Reporting"},
		Transitions: []TransitionRow{
			{From: "Idle", On: EdgeAdvance, To: "Analyzing"},
			{From: "Analyzing", On: EdgeAdvance, To: "Executing"},
			{From: "Executing", On: EdgeAdvance, To: "Verifying"},
			{From: "Verifying", On: EdgeAdvance, To: "Reporting"},
			{From: "Verifying", On: EdgeRetryDevelop, To: "Executing"},
		},
		Nodes: []NodeView{
			{Name: "judge", Phase: "Analyzing", Unit: "agent"},
			{Name: "developer-system", Phase: "Executing", Unit: "service", Service: "developer-system", Op: "develop"},
			{Name: "verify", Phase: "Verifying", Unit: "service", Service: "developer-system", Op: "acceptance"},
		},
	}
	spawner := &fakeSpawner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return spec }), ServiceSpawns: spawner})
	runs.StartRun(w5svcRec("w5svc-t5"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs.Advance() // →Executing 挂起+spawn1
	runs.ServiceSignal(w5svcDone(0, ""), "sess-a")
	runs.Advance()                                 // →Verifying 挂起+spawn2
	runs.ServiceSignal(w5svcDone(0, ""), "sess-b") // 续行：running@Verifying（验收执行完）
	// #39 验收声明 + 恒卡 gate → retry-develop 回退。
	runs.opts.VerifyGate = VerifyGateFunc(func(RunRecord) VerifyVerdict {
		return VerifyVerdict{OK: false, AuditID: "audit-w5", ErrorFindings: 1, Note: "R-PUB 违规"}
	})
	runs.mu.Lock()
	r := &runs.ring[len(runs.ring)-1]
	r.SpecSource = SpecObject
	r.Verification = VerificationView{Mode: "both", Connector: "connectops-code-audit", Op: "audit", OnFail: EdgeRetryDevelop, MaxRetryLoops: 2}
	r.OnFailed = OnFailedView{MaxAttempts: 1}
	runs.mu.Unlock()
	if n := runs.Advance(); n != 1 {
		t.Fatalf("retry-develop 应迁移 1 步，得 %d", n)
	}
	last := runAt(runs, 0)
	if last.Status != RunSuspended || last.SuspendWhy != SuspendService || last.Phase != "Executing" {
		t.Fatalf("回退应落 Executing(service) 挂起，得 %s/%s/%s", last.Phase, last.Status, last.SuspendWhy)
	}
	if _, ok := w5svcHistRow(last, EdgeRetryDevelop); !ok {
		t.Fatal("回退轨迹行应 on=retry-develop")
	}
	if len(spawner.seen) != 3 {
		t.Fatalf("回退落 service 节点应派发重修拉起（共 3 次），得 %d", len(spawner.seen))
	}

	// 回退后的 service 挂起超时照常走闸（起跑锚=改写后的 retry-develop 行——不漏判）；
	// 重试后完成回执照常续行（不误杀）。
	w5svcAgeAnchor(t, runs, 0, serviceSuspendTimeout+time.Minute)
	runs.Advance()
	last = runAt(runs, 0)
	if h, ok := w5svcHistRow(last, EdgeServiceRetry); !ok || last.Status != RunSuspended {
		t.Fatalf("回退后的挂起超时应重试，得 %s %+v", last.Status, h)
	}
	runs.ServiceSignal(w5svcDone(0, ""), "sess-c")
	if last = runAt(runs, 0); last.Status != RunRunning || last.SuspendWhy != "" {
		t.Fatalf("重试后完成回执应照常续行，得 %s/%s", last.Status, last.SuspendWhy)
	}
	if runs.State().ServiceTimedOut != 0 {
		t.Fatalf("retry-develop 交互全程零超时终态，得 %d", runs.State().ServiceTimedOut)
	}
}

// TestW5SvcTimeoutForkJoinNoResidue 判断分叉（decision 边）回执续行：Verifying 挂起后经
// decision=go-deploy 直落 Deploying(service)——新相位独立计时（旧相位锚不误用），新相位再超
// →重试一次→失败终态（run 级重试计数一次、终态幂等）。
func TestW5SvcTimeoutForkJoinNoResidue(t *testing.T) {
	spec := SpecView{
		Phases: []string{"Idle", "Analyzing", "Executing", "Verifying", "Deploying", "Reporting"},
		Transitions: []TransitionRow{
			{From: "Idle", On: EdgeAdvance, To: "Analyzing"},
			{From: "Analyzing", On: EdgeAdvance, To: "Executing"},
			{From: "Executing", On: EdgeAdvance, To: "Verifying"},
			{From: "Verifying", On: "go-deploy", To: "Deploying"},
			{From: "Verifying", On: EdgeAdvance, To: "Reporting"},
			{From: "Deploying", On: EdgeAdvance, To: "Reporting"},
		},
		Nodes: []NodeView{
			{Name: "judge", Phase: "Analyzing", Unit: "agent"},
			{Name: "developer-system", Phase: "Executing", Unit: "service", Service: "developer-system", Op: "develop"},
			{Name: "verify", Phase: "Verifying", Unit: "service", Service: "developer-system", Op: "acceptance"},
			{Name: "deploy-system", Phase: "Deploying", Unit: "service", Service: "deploy-system", Op: "release"},
		},
	}
	spawner := &fakeSpawner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return spec }), ServiceSpawns: spawner})
	runs.StartRun(w5svcRec("w5svc-t6"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs.Advance() // →Executing 挂起+spawn1
	runs.ServiceSignal(w5svcDone(0, ""), "sess-0")
	runs.Advance() // →Verifying 挂起+spawn2
	// 完成回执带判断词 → 沿判断边直落 Deploying（service 节点）→挂起+spawn3。
	runs.ServiceSignal(w5svcDone(0, "go-deploy"), "sess-a")
	last := runAt(runs, 0)
	if last.Status != RunSuspended || last.SuspendWhy != SuspendService || last.Phase != "Deploying" {
		t.Fatalf("decision 续行应落 Deploying 挂起，得 %s/%s/%s", last.Phase, last.Status, last.SuspendWhy)
	}
	if len(spawner.seen) != 3 {
		t.Fatalf("Deploying 落点应派发拉起（Executing/Verifying/Deploying 共 3 次），得 %d", len(spawner.seen))
	}
	// 新相位独立计时：只拨老 Deploying 锚（旧相位 service-spawn 行不被误用）。
	w5svcAgeAnchor(t, runs, 0, serviceSuspendTimeout+time.Minute)
	runs.Advance()
	last = runAt(runs, 0)
	if h, ok := w5svcHistRow(last, EdgeServiceRetry); !ok || h.From != "Deploying" {
		t.Fatalf("Deploying 应独立计时重试（From=Deploying），得 %+v", h)
	}
	if len(spawner.seen) != 4 {
		t.Fatalf("Deploying 重试应再派发（共 4 次），得 %d", len(spawner.seen))
	}
	// Deploying 再超 → 失败终态（判断边词残余不误杀：终态恰一次）。
	w5svcAgeAnchor(t, runs, 0, serviceSuspendTimeout+time.Minute)
	runs.Advance()
	last = runAt(runs, 0)
	if last.Status != RunFailed {
		t.Fatalf("Deploying 再超应失败终态，得 %s/%s", last.Status, last.SuspendWhy)
	}
	runs.Advance()
	if runs.State().ServiceTimedOut != 1 || w5svcCountRows(runAt(runs, 0), EdgeServiceTimeout) != 1 {
		t.Fatalf("终态应幂等: timedOut=%d rows=%d", runs.State().ServiceTimedOut, w5svcCountRows(runAt(runs, 0), EdgeServiceTimeout))
	}
	if n := w5svcCountRows(runAt(runs, 0), EdgeServiceRetry); n != 1 {
		t.Fatalf("run 级重试一次（共 1 条 retry 行），得 %d", n)
	}
}

// TestW5SvcTimeoutCompleteBeatsRetry 完成回执先到=续行生效：锚已超阈值但完成信号先于推进拍
// 到达——run 已不在 service 挂起态，闸不再作用（不误杀在途回执）。
func TestW5SvcTimeoutCompleteBeatsRetry(t *testing.T) {
	spawner := &fakeSpawner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return w5svcDevSpec }), ServiceSpawns: spawner})
	runs.StartRun(w5svcRec("w5svc-t7"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs.Advance() // →Executing 挂起+spawn1
	w5svcAgeAnchor(t, runs, 0, serviceSuspendTimeout+time.Minute)
	runs.ServiceSignal(w5svcDone(0, ""), "sess-1") // 完成先到（run 翻 running）
	if last := runAt(runs, 0); last.Status != RunRunning || last.SuspendWhy != "" {
		t.Fatalf("完成回执应续行，得 %s/%s", last.Status, last.SuspendWhy)
	}
	runs.Advance() // running 续行——闸不再作用（无 retry 行）
	if _, ok := w5svcHistRow(runAt(runs, 0), EdgeServiceRetry); ok {
		t.Fatal("完成续行后不应再落重试行（闸不误杀在途回执）")
	}
	runs.Advance() // Reporting 序列尾→收束
	if last := runAt(runs, 0); last.Status != RunConverged {
		t.Fatalf("应正常收束，得 %s", last.Status)
	}
	if runs.State().ServiceTimedOut != 0 || len(spawner.seen) != 1 {
		t.Fatalf("全程零超时零重试: timedOut=%d spawns=%d", runs.State().ServiceTimedOut, len(spawner.seen))
	}
}

// TestW5SvcTimeoutAnchorScopedPerRun 多 run 各自锚独立：只拨老 run1 的锚——重试/终态只作用
// run1，run2 不被跨 run 误伤（定向回执照常续行 run2）。
func TestW5SvcTimeoutAnchorScopedPerRun(t *testing.T) {
	spawner := &fakeSpawner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return w5svcDevSpec }), ServiceSpawns: spawner})
	runs.StartRun(w5svcRec("w5svc-t8a"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs.StartRun(w5svcRec("w5svc-t8b"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs.Advance() // 两 run 同拍各自落 Executing 挂起+拉起
	if len(spawner.seen) != 2 {
		t.Fatalf("两 run 应各派发一次（共 2），得 %d", len(spawner.seen))
	}
	w5svcAgeAnchor(t, runs, 0, serviceSuspendTimeout+time.Minute) // 只拨老 run1
	runs.Advance()
	r1, r2 := runAt(runs, 0), runAt(runs, 1)
	if _, ok := w5svcHistRow(r1, EdgeServiceRetry); !ok {
		t.Fatal("超时的 run1 应落重试行")
	}
	if _, ok := w5svcHistRow(r2, EdgeServiceRetry); ok {
		t.Fatal("未超时的 run2 不应被跨 run 误伤")
	}
	if len(spawner.seen) != 3 {
		t.Fatalf("只有 run1 应再派发（共 3），得 %d", len(spawner.seen))
	}
	// run2 定向完成回执照常续行；run1 保持挂起（其闸独立计时）。
	runs.ServiceSignal(w5svcDone(r2.Run, ""), "sess-r2")
	if r2 = runAt(runs, 1); r2.Status != RunRunning {
		t.Fatalf("定向回执应续行 run2，得 %s/%s", r2.Status, r2.SuspendWhy)
	}
	if r1 = runAt(runs, 0); r1.Status != RunSuspended || r1.SuspendWhy != SuspendService {
		t.Fatalf("run1 应保持 service 挂起，得 %s/%s", r1.Status, r1.SuspendWhy)
	}
}

// TestServiceRetryRespawnsAfterRetire #126 回归：service 挂起超时重试必须伴随真实重拉起
// （新 spawn seq/新在途投影），不能被同 run+node 单飞锁吞掉。死 pid 投影先翻 stale 收口，
// 重试派发才真正受理新会话——杜绝「service-retry 只留轨迹不重拉、父链 fanout 永久悬挂」。
func TestServiceRetryRespawnsAfterRetire(t *testing.T) {
	spawns := NewServiceSpawnLog(nil)
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return w5svcDevSpec }), ServiceSpawns: spawns})
	runs.StartRun(w5svcRec("w6svc126-respawn"), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/w5svc-dev"})
	runs.Advance() // Analyzing→Executing：落 service 挂起+首次拉起

	st := spawns.State()
	if len(st.Records) != 1 || st.Records[0].Status != SpawnSpawned {
		t.Fatalf("首次拉起投影不符: %+v", st.Records)
	}
	first := st.Records[0]
	if !spawns.AttachSession(first.Seq, "pid:1738605") { // cored 重启被杀的死 pid 锚
		t.Fatal("会话锚回填失败")
	}

	// 锚拨老 → 超时重试：旧死会话投影翻 stale，重试拉起落新 seq（不再被单飞 dedup）。
	w5svcAgeAnchor(t, runs, 0, serviceSuspendTimeout+time.Minute)
	runs.Advance()

	st = spawns.State()
	if len(st.Records) != 2 {
		t.Fatalf("重试必须真实重拉起（新投影），得 %d 条: %+v", len(st.Records), st.Records)
	}
	if st.Records[0].Status != SpawnStale {
		t.Fatalf("旧死会话投影应翻 stale 收口，得 %s", st.Records[0].Status)
	}
	if st.Records[1].Status != SpawnSpawned || st.Records[1].Seq <= first.Seq {
		t.Fatalf("新拉起应为新的在途 seq，得 %+v", st.Records[1])
	}
	// 完成信号收口到新投影（不误伤已 stale 的旧投影）。
	if rec, _, ok := spawns.MarkCompleted(first.Run, first.Node, SpawnCompleted); !ok || rec.Seq != st.Records[1].Seq {
		t.Fatalf("完成应命中新拉起投影: ok=%v rec=%+v", ok, rec)
	}
}

// TestSweepThresholdForServiceFollowsGovernance 2026-12-07 诊断（run 28540/28541）：service
// 挂起的 sweep 阈值须与挂起闸同源放宽——闸放宽而 sweep 不放=只换谁杀 run（sweep 自 run
// StartedAt 起算，重试刷新不了）。缺省 20m<30m base=零翻转；声明 60m→70m（+10m 保险丝）。
func TestSweepThresholdForServiceFollowsGovernance(t *testing.T) {
	base := 30 * time.Minute
	if got := sweepThresholdFor(base, "service", scheme.RunGovernanceConfig{}); got != base {
		t.Fatalf("零声明 service sweep=%v，期望 base=%v", got, base)
	}
	if got := sweepThresholdFor(base, "service", scheme.RunGovernanceConfig{ServiceSuspendTimeout: 20 * time.Minute}); got != base {
		t.Fatalf("缺省 20m service sweep=%v，期望 base=%v（零翻转）", got, base)
	}
	if got := sweepThresholdFor(base, "service", scheme.RunGovernanceConfig{ServiceSuspendTimeout: 60 * time.Minute}); got != 70*time.Minute {
		t.Fatalf("声明 60m service sweep=%v，期望 70m（+10m 溢出保险丝）", got)
	}
}
