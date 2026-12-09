// opsrun_test.go —— connectops 节点真执行面验收（2026-11-28 用户裁定「做成workflow的一个节点。
// 即gh-release包括git push/release[scheme调用]」——opsrun.go）：落点挂起（suspendWhy=connectops
// + on=connectops-run）→ 回执续行（on=connectops-resume + Note 摘要）/ 失败留挂起
// （on=connectops-error）；零翻转口径=Runner 缺席时非交付节点纯查表推进，交付类 op
// （#228）fail-closed 显式失败。
package workflow

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// opsSpec 测试 spec：Idle→Deploying(connectops)→Reporting，节点带 Connector/Params 投影。
var opsSpec = SpecView{
	Phases: []string{"Idle", "Deploying", "Reporting"},
	Transitions: []TransitionRow{
		{From: "Idle", On: "advance", To: "Deploying"},
		{From: "Deploying", On: "advance", To: "Reporting"},
	},
	Nodes: []NodeView{
		{Name: "gh-release", Phase: "Deploying", Unit: "connectops", Connector: "connectops-docs",
			Op: "release-publish", Params: map[string]any{"repo": "core_system_workservice"}},
	},
}

func opsRunRec() TriggerRecord {
	return TriggerRecord{
		Seq: 1, EventID: "evt-ops-1", Type: "ReconcileTick", DedupKey: "d-ops-1",
		At: time.Now(), ReceivedAt: time.Now(), Route: "workflows/dev-loop",
		Involved: "Task/global/t-ops", Exec: ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"},
	}
}

// 落点→挂起（connectops-run 行）→成功回执→续行（connectops-resume 行+Note）。
func TestOpsNodeSuspendResume(t *testing.T) {
	runner := &fakeOpsRunner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return opsSpec }), ConnectOpsRunner: runner})
	runs.StartRun(opsRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"})
	runs.Advance() // Idle→Deploying（connectops 落点挂起）

	st := runs.State()
	last := st.Runs[len(st.Runs)-1]
	if last.Phase != "Deploying" || last.Status != RunSuspended || last.SuspendWhy != SuspendOps {
		t.Fatalf("connectops 落点相位/状态/因由=%s/%s/%s，欲 Deploying/suspended/connectops", last.Phase, last.Status, last.SuspendWhy)
	}
	h := last.History[len(last.History)-1]
	if h.On != EdgeOpsRun {
		t.Fatalf("落点迁移行 on=%s，欲 %s", h.On, EdgeOpsRun)
	}
	// #244 派发即留锚：落点行即带 connector/op/params 证据（不等到失败才可回指）。
	if !strings.Contains(h.Evidence, `"connector":"connectops-docs"`) || !strings.Contains(h.Evidence, `"op":"release-publish"`) ||
		!strings.Contains(h.Evidence, `"repo":"core_system_workservice"`) {
		t.Fatalf("落点行应带派发锚证据，得 %q", h.Evidence)
	}
	// 派发=出锁 goroutine（非阻塞契约）——轮询等待受理落账。
	deadline := time.Now().Add(2 * time.Second)
	for len(runner.snapshot()) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("执行面未派发（2s 超时）")
		}
		time.Sleep(5 * time.Millisecond)
	}
	seen := runner.snapshot()
	if seen[0].node.Connector != "connectops-docs" || seen[0].node.Op != "release-publish" {
		t.Fatalf("执行面未按节点 Connector/Op 派发：%+v", seen)
	}

	runs.OpsSignal(last.Run, last.Workflow, "docs committed abc1234", true, "")
	st = runs.State()
	last = st.Runs[len(st.Runs)-1]
	if last.Status != RunRunning || last.SuspendWhy != "" {
		t.Fatalf("成功回执后续行状态=%s/%s，欲 running/（空）", last.Status, last.SuspendWhy)
	}
	h = last.History[len(last.History)-1]
	if h.On != EdgeOpsResume || h.Note != "docs committed abc1234" {
		t.Fatalf("续行行 on/note=%s/%q，欲 %s/docs committed abc1234", h.On, h.Note, EdgeOpsResume)
	}

	// 续行后机械推进：Deploying→Reporting→无出边收束（F-04 末步收束）。
	runs.Advance()
	runs.Advance()
	st = runs.State()
	last = st.Runs[len(st.Runs)-1]
	if last.Status != RunConverged {
		t.Fatalf("末步应收束 converged，得 %s", last.Status)
	}
}

// 失败回执→保持挂起（connectops-error 行+显式错误）——缺口可见不静默。
func TestOpsNodeFailureStaysSuspended(t *testing.T) {
	runner := &fakeOpsRunner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return opsSpec }), ConnectOpsRunner: runner})
	runs.StartRun(opsRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"})
	runs.Advance()
	st := runs.State()
	last := st.Runs[len(st.Runs)-1]

	evidence := OpsEvidenceText("connectops-docs", "release-publish", "Deploying", "interface",
		map[string]any{"repo": "core_system_workservice", "token": "secret-value"}, "github REST POST: HTTP 504（gateway timeout）")
	runs.OpsSignalEvidence(last.Run, last.Workflow, "op 执行失败: 连接器 connectops-docs 未注册", evidence, false, "")
	st = runs.State()
	last = st.Runs[len(st.Runs)-1]
	if last.Status != RunSuspended || last.SuspendWhy != SuspendOps {
		t.Fatalf("失败回执后应保持挂起，得 %s/%s", last.Status, last.SuspendWhy)
	}
	h := last.History[len(last.History)-1]
	if h.On != EdgeOpsError || h.Note == "" {
		t.Fatalf("失败行 on/note=%s/%q，欲 %s/非空显式错误", h.On, h.Note, EdgeOpsError)
	}
	// #244 失败即证据：原始错误 + 派发参数随行；敏感参数脱敏。
	if !strings.Contains(h.Evidence, "HTTP 504") || !strings.Contains(h.Evidence, `"repo":"core_system_workservice"`) {
		t.Fatalf("失败行应带原始错误与参数证据，得 %q", h.Evidence)
	}
	if strings.Contains(h.Evidence, "secret-value") || !strings.Contains(h.Evidence, `"token":"***"`) {
		t.Fatalf("失败证据应脱敏 token，得 %q", h.Evidence)
	}
}

// 零翻转口径：Runner 缺席（nil）=非交付类 connectops 节点照旧纯查表推进不挂起；
// 交付类 op（#228：issue-comment/issue-close/repo-push/release-publish）fail-closed 显式失败。
func TestOpsNodeAbsentRunnerZeroFlip(t *testing.T) {
	spec := SpecView{
		Phases: []string{"Idle", "Verifying", "Reporting"},
		Transitions: []TransitionRow{
			{From: "Idle", On: "advance", To: "Verifying"},
			{From: "Verifying", On: "advance", To: "Reporting"},
		},
		Nodes: []NodeView{
			{Name: "verify", Phase: "Verifying", Unit: "connectops", Connector: "connectops-code-audit", Op: "audit"},
		},
	}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return spec })})
	runs.StartRun(opsRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"})
	runs.Advance()
	runs.Advance()
	st := runs.State()
	last := st.Runs[len(st.Runs)-1]
	if last.Status == RunSuspended {
		t.Fatalf("Runner 缺席=零翻转（不挂起），得 %s/%s", last.Status, last.SuspendWhy)
	}
	if last.Status != RunConverged {
		t.Fatalf("非交付类 connectops 节点 Runner 缺席应纯查表推进至 converged，得 %s/%s", last.Status, last.SuspendWhy)
	}
}

// TestOpsDeliveryNodeAbsentRunnerFailsClosed #228：交付类 op 在 ConnectOpsRunner 缺席时
// 不再静默 converged——显式失败终态 + history 缺口注记（外部世界零变化可见）。
func TestOpsDeliveryNodeAbsentRunnerFailsClosed(t *testing.T) {
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return opsSpec })})
	runs.StartRun(opsRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"})
	// 受理首步 Idle→Deploying（gh-release=release-publish 交付节点）即 fail-closed。
	st := runs.State()
	last := st.Runs[len(st.Runs)-1]
	if last.Phase != "Deploying" || last.Status != RunFailed {
		t.Fatalf("交付类节点 Runner 缺席应显式失败，得 %s/%s/%s", last.Phase, last.Status, last.SuspendWhy)
	}
	h := last.History[len(last.History)-1]
	if h.On != EdgeOpsRun || !strings.Contains(h.Note, "CORE_SYSTEM_CONNECTOPS_RUN") || !strings.Contains(h.Note, "release-publish") {
		t.Fatalf("失败行应留缺口注记（op+配置项），得 on=%s note=%q", h.On, h.Note)
	}
	// 失败终态不迁移（父 join 按失败如实计，不冒充完成）。
	runs.Advance()
	if got := runs.State().Runs[len(st.Runs)-1].Status; got != RunFailed {
		t.Fatalf("失败终态不应再迁移，得 %s", got)
	}
}

// TestOpsDeliveryNodeMidChainFailsClosed #228：交付节点在链中段（非受理首步）经 Advance
// 落点同样 fail-closed——history 行 from/to 如实（缺口可见），run 不继续迁移。
func TestOpsDeliveryNodeMidChainFailsClosed(t *testing.T) {
	spec := SpecView{
		Phases: []string{"Idle", "Verifying", "Feedback", "Reporting"},
		Transitions: []TransitionRow{
			{From: "Idle", On: "advance", To: "Verifying"},
			{From: "Verifying", On: "advance", To: "Feedback"},
			{From: "Feedback", On: "advance", To: "Reporting"},
		},
		Nodes: []NodeView{
			{Name: "issue-feedback", Phase: "Feedback", Unit: "connectops", Connector: "connectops-gh", Op: "issue-comment"},
		},
	}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return spec })})
	runs.StartRun(opsRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"})
	runs.Advance() // 受理首步落 Verifying（非交付节点），本拍 Verifying→Feedback（交付落点）
	st := runs.State()
	last := st.Runs[len(st.Runs)-1]
	if last.Phase != "Feedback" || last.Status != RunFailed {
		t.Fatalf("链中段交付节点 Runner 缺席应显式失败，得 %s/%s/%s", last.Phase, last.Status, last.SuspendWhy)
	}
	h := last.History[len(last.History)-1]
	if h.From != "Verifying" || h.To != "Feedback" || h.On != EdgeOpsRun || !strings.Contains(h.Note, "issue-comment") {
		t.Fatalf("失败行应如实留迁移+缺口注记，得 %+v", h)
	}
}

// ageOpsAnchor 白盒把 run 末个 connectops 起跑锚（connectops-run / connectops-retry）的
// At 改写为 age 之前——构造超阈值挂起前置态（超时闸按 history 锚计时，无需真等 15min）。
func ageOpsAnchor(t *testing.T, runs *RunLog, age time.Duration) {
	t.Helper()
	runs.mu.Lock()
	defer runs.mu.Unlock()
	run := &runs.ring[len(runs.ring)-1]
	for i := len(run.History) - 1; i >= 0; i-- {
		if run.History[i].On == EdgeOpsRun || run.History[i].On == EdgeOpsRetry {
			run.History[i].At = stampNano(time.Now().Add(-age))
			return
		}
	}
	t.Fatalf("未找到 connectops 起跑锚: %+v", run.History)
}

// 超时闸：connectops-error 后挂死超阈值→自动重试一次（再派发 RunOp + connectops-retry
// 行）→再挂超阈值→失败终态（connectops-timeout 行）——父 join 按失败如实计。
func TestOpsSuspendTimeoutRetryThenFail(t *testing.T) {
	runner := &countedOpsRunner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return opsSpec }), ConnectOpsRunner: runner})
	runs.StartRun(opsRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"})
	runs.Advance() // Idle→Deploying（connectops 落点挂起，首次派发）
	st := runs.State()
	last := st.Runs[len(st.Runs)-1]

	// connectops-error 留挂起（run138 实证形态）——此后无人 resume。
	failEv := OpsEvidenceText("connectops-gh", "workflow-dispatch", "Publishing", "http",
		map[string]any{"repo": "core_system_workservice", "workflow": "build-image.yml", "ref": "main"},
		"github REST POST /actions/workflows/build-image.yml/dispatches: context deadline exceeded")
	runs.OpsSignalEvidence(last.Run, last.Workflow, "op 执行失败: 网关超时", failEv, false, "")

	// 超阈值→自动重试一次。
	ageOpsAnchor(t, runs, opsSuspendTimeout+time.Minute)
	runs.Advance()
	st = runs.State()
	last = st.Runs[len(st.Runs)-1]
	if last.Status != RunSuspended || last.SuspendWhy != SuspendOps {
		t.Fatalf("重试后应保持 connectops 挂起，得 %s/%s", last.Status, last.SuspendWhy)
	}
	h := last.History[len(last.History)-1]
	if h.On != EdgeOpsRetry {
		t.Fatalf("超时重试行 on=%s，欲 %s", h.On, EdgeOpsRetry)
	}
	deadline := time.Now().Add(2 * time.Second)
	for runner.count() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("重试未再派发 RunOp（2s 超时，count=%d）", runner.count())
		}
		time.Sleep(5 * time.Millisecond)
	}

	// 重试后仍挂死超阈值→失败终态（不再重试）。
	ageOpsAnchor(t, runs, opsSuspendTimeout+time.Minute)
	runs.Advance()
	st = runs.State()
	last = st.Runs[len(st.Runs)-1]
	if last.Status != RunFailed {
		t.Fatalf("重试后仍挂起应落失败终态，得 %s/%s", last.Status, last.SuspendWhy)
	}
	h = last.History[len(last.History)-1]
	if h.On != EdgeOpsTimeout {
		t.Fatalf("超时终态行 on=%s，欲 %s", h.On, EdgeOpsTimeout)
	}
	// #244 超时不是结论：终态行携带最近派发错误与参数锚，供页面展开对账。
	if !strings.Contains(h.Evidence, `"outcome":"timeout"`) || !strings.Contains(h.Evidence, "context deadline exceeded") ||
		!strings.Contains(h.Evidence, `"workflow":"build-image.yml"`) || !strings.Contains(h.Evidence, `"ref":"main"`) {
		t.Fatalf("超时终态行应带最近派发证据，得 %q", h.Evidence)
	}
	if runner.count() != 2 {
		t.Fatalf("失败终态不应再派发，RunOp 次数=%d，欲 2", runner.count())
	}
}

// 零翻转口径：ConnectOpsRunner 缺席（nil）=超时闸不作用（既有行为面不变）。
func TestOpsSuspendTimeoutAbsentRunnerZeroFlip(t *testing.T) {
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return opsSpec })})
	runs.StartRun(opsRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"})
	runs.mu.Lock()
	run := &runs.ring[len(runs.ring)-1]
	run.Status = RunSuspended
	run.SuspendWhy = SuspendOps
	run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeOpsRun, At: stampNano(time.Now().Add(-opsSuspendTimeout - time.Minute))})
	runs.mu.Unlock()

	runs.Advance()
	st := runs.State()
	last := st.Runs[len(st.Runs)-1]
	if last.Status != RunSuspended || last.SuspendWhy != SuspendOps {
		t.Fatalf("Runner 缺席=零翻转（闸不作用），得 %s/%s", last.Status, last.SuspendWhy)
	}
}

// countedOpsRunner 计数式 op 执行面替身（带锁——重试派发在 goroutine，避免测试读竞争）。
type countedOpsRunner struct {
	mu sync.Mutex
	n  int
}

func (c *countedOpsRunner) RunOp(run RunRecord, node NodeView) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
}

func (c *countedOpsRunner) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

// fakeOpsRunner op 执行面测试替身（记录受理节点投影；派发在 goroutine，读侧加锁）。
type fakeOpsRunner struct {
	mu   sync.Mutex
	seen []spawnReq
}

func (f *fakeOpsRunner) RunOp(run RunRecord, node NodeView) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, spawnReq{run: run, node: node})
}

func (f *fakeOpsRunner) snapshot() []spawnReq {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]spawnReq(nil), f.seen...)
}

// service 首步落点（2026-11-28 sybran-release-update 用户自有 workflow——首步直落 unit=service
// 且 ServiceSpawner 挂接 → 挂起+派发；缺口与 ops 钩子同源同修）。
func TestServiceNodeFirstStepSuspend(t *testing.T) {
	spec := SpecView{
		Phases: []string{"Idle", "Reporting"},
		Transitions: []TransitionRow{
			{From: "Idle", On: "advance", To: "Reporting"},
		},
		Nodes: []NodeView{
			{Name: "dispatch-update", Phase: "Reporting", Unit: "service", Service: "sybran-test-agent", Op: "update-on-release"},
		},
	}
	spawner := &fakeSpawner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return spec }), ServiceSpawns: spawner})
	runs.StartRun(serviceRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"})
	st := runs.State()
	last := st.Runs[len(st.Runs)-1]
	if last.Phase != "Reporting" || last.Status != RunSuspended || last.SuspendWhy != SuspendService {
		t.Fatalf("service 首步落点相位/状态/因由=%s/%s/%s，欲 Reporting/suspended/service", last.Phase, last.Status, last.SuspendWhy)
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(spawner.seen) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("拉起面未派发（2s 超时）")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if spawner.seen[0].node.Service != "sybran-test-agent" {
		t.Fatalf("拉起未按 service 声明派发：%+v", spawner.seen[0].node)
	}
}

// 判断分叉（2026-11-28 用户裁决「workflow做分叉」）：service 完成回执携带 decision 词 →
// 查表命中判断边立即走（history on=release）→ 落点钩子/机械推进照常。
func TestServiceDecisionBranch(t *testing.T) {
	spec := SpecView{
		Phases: []string{"Idle", "Verifying", "Released", "Reporting"},
		Transitions: []TransitionRow{
			{From: "Idle", On: "advance", To: "Verifying"},
			{From: "Verifying", On: "advance", To: "Reporting"}, // 默认：跳过发版
			{From: "Verifying", On: "release", To: "Released"},  // 判断边
			{From: "Released", On: "advance", To: "Reporting"},
		},
		Nodes: []NodeView{
			{Name: "verify", Phase: "Verifying", Unit: "service", Service: "developer-system", Op: "acceptance"},
		},
	}
	spawner := &fakeSpawner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return spec }), ServiceSpawns: spawner})
	runs.StartRun(serviceRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"})
	st := runs.State()
	last := st.Runs[len(st.Runs)-1]

	runs.ServiceSignal(TriggerRecord{
		Type: SignalServiceDone, Involved: "Workflow/global/dev-loop", TargetRun: last.Run,
		Decision: "release", At: time.Now(), ReceivedAt: time.Now(),
	}, "sess-1")
	st = runs.State()
	last = st.Runs[len(st.Runs)-1]
	if last.Phase != "Released" || last.Status != RunRunning {
		t.Fatalf("decision=release 应沿判断边走 Released/running，得 %s/%s", last.Phase, last.Status)
	}
	var branchRow *HistoryRow
	for i := range last.History {
		if last.History[i].On == "release" {
			branchRow = &last.History[i]
		}
	}
	if branchRow == nil || branchRow.From != "Verifying" || branchRow.To != "Released" {
		t.Fatalf("判断边迁移行缺席或端点错： %+v", last.History)
	}
	runs.Advance() // Released→Reporting
	runs.Advance() // 无出边 → converged
	st = runs.State()
	last = st.Runs[len(st.Runs)-1]
	if last.Status != RunConverged {
		t.Fatalf("分叉后应收束，得 %s", last.Status)
	}
}

// 未携带 decision=机械 advance 兜底（默认路径不动——advance 边=默认跳过发版词形）。
func TestServiceNoDecisionDefaultAdvance(t *testing.T) {
	spec := SpecView{
		Phases: []string{"Idle", "Verifying", "Released", "Reporting"},
		Transitions: []TransitionRow{
			{From: "Idle", On: "advance", To: "Verifying"},
			{From: "Verifying", On: "advance", To: "Reporting"},
			{From: "Verifying", On: "release", To: "Released"},
			{From: "Released", On: "advance", To: "Reporting"},
		},
		Nodes: []NodeView{
			{Name: "verify", Phase: "Verifying", Unit: "service", Service: "developer-system", Op: "acceptance"},
		},
	}
	spawner := &fakeSpawner{}
	runs := NewRunLog(&RunOptions{Specs: SpecFunc(func(string) SpecView { return spec }), ServiceSpawns: spawner})
	runs.StartRun(serviceRunRec(), ExecutorBinding{Executor: ExecWorkflow, Target: "workflows/dev-loop"})
	st := runs.State()
	last := st.Runs[len(st.Runs)-1]

	runs.ServiceSignal(TriggerRecord{
		Type: SignalServiceDone, Involved: "Workflow/global/dev-loop", TargetRun: last.Run,
		At: time.Now(), ReceivedAt: time.Now(),
	}, "sess-1")
	runs.Advance()
	st = runs.State()
	last = st.Runs[len(st.Runs)-1]
	if last.Phase != "Reporting" {
		t.Fatalf("无 decision 应机械 advance 落 Reporting（默认跳过发版），得 %s", last.Phase)
	}
}
