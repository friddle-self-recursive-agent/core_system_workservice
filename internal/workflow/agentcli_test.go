// agentcli_test.go —— openai CLI agent 执行单元机械锚（issue #324 feat(agent)——agent 执行
// 单元支持 openai CLI（codex 类）作为 LLM provider）：
//   ① 形态解析：agentCLINodeOf 判据=unit=agent ∧ executor≠inner ∧ provider=openai-cli
//     （provider 空/其它形态/executor=inner 不命中——DSH/inner 通路零翻转）；
//   ② 挂起-启动面：落点即挂起（suspendWhy=agent-cli，on=agentcli-spawn）+ OpenAICLISpawns
//     启动投影（单飞幂等）；OpenAICLISpawns 缺席=零翻转（照旧纯查表推进）；
//   ③ 完成续行：AgentCLISignal 落 agentcli-resume 行 + 会话锚回填（G-08 口径）+ decision
//     判断分叉；error 级=落 agentcli-error 行保持挂起
//   ④ 三种失败显式原因（R-ENG-15 不静默）：登录超时（AgentCLILoginTimeout 显式失败终态
//     「等待 openai 登录超时」）/挂起超时闸（重试一次→失败终态）/桥不可达（投影 failed）。
package workflow

import (
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
)

func agentCLITestDecl() string {
	return `apiVersion: core/v1
kind: Workflow
metadata: {name: agentcli-wf, scope: global}
spec:
  phases:
    - {name: idle, phase: Idle}
    - {name: cli-agent, phase: Analyzing, unit: agent, provider: openai-cli, op: judge-thing}
    - {name: done, phase: Reporting}
  transitions:
    - {from: Idle, on: advance, to: Analyzing}
    - {from: Analyzing, on: advance, to: Reporting}
`
}

func newAgentCLIRunLog(t *testing.T, spawner AgentCLISpawner) *RunLog {
	t.Helper()
	r := NewRunLog(&RunOptions{
		Specs: DocsSpecs{Lookup: func(name string) ([]byte, bool) {
			if name == "agentcli-wf" {
				return []byte(agentCLITestDecl()), true
			}
			return nil, false
		}},
		ParentDedupWindow: -1,
	})
	if spawner != nil {
		r.opts.OpenAICLISpawns = spawner
	}
	return r
}

// ① 形态解析判据：openai-cli 命中；provider 空/其它、executor=inner、unit 非 agent 不命中。
func TestAgentCLINodeOfWordForms(t *testing.T) {
	nodes := []NodeView{
		{Name: "a", Phase: "P1", Unit: "agent", Provider: "openai-cli"},
		{Name: "b", Phase: "P2", Unit: "agent"},                            // provider 空=DSH 通路
		{Name: "c", Phase: "P3", Unit: "agent", Provider: "openai-default"}, // 其它 provider 形态
		{Name: "d", Phase: "P4", Unit: "agent", Executor: "inner", Provider: "openai-cli"}, // inner 归轻量面
		{Name: "e", Phase: "P5", Unit: "service", Provider: "openai-cli"},  // unit 非 agent
	}
	if n, ok := agentCLINodeOf(nodes, "P1"); !ok || n.Name != "a" {
		t.Fatalf("openai-cli agent 节点应命中，got ok=%v node=%v", ok, n)
	}
	for _, p := range []string{"P2", "P3", "P4", "P5", "P9"} {
		if _, ok := agentCLINodeOf(nodes, p); ok {
			t.Fatalf("相位 %s 不应命中 openai-cli 面（DSH/inner/service/缺席零翻转）", p)
		}
	}
}

// ② 落点挂起+启动投影；投影单飞幂等；启动投影出现≠已执行（诚实投影）。
func TestAgentCLILandingSuspendsAndSpawns(t *testing.T) {
	log := NewAgentCLISpawnLog(nil)
	r := newAgentCLIRunLog(t, log)
	r.StartRun(TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", DedupKey: "agentcli-test:1", ReceivedAt: time.Now(),
		Route: "workflows/agentcli-wf", Owner: "core",
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "agentcli-wf"})
	r.Advance() // Idle → Analyzing（openai-cli 落点）
	st := r.State()
	if len(st.Runs) != 1 {
		t.Fatalf("run 数=%d", len(st.Runs))
	}
	run := st.Runs[0]
	if run.Status != RunSuspended || run.SuspendWhy != SuspendAgentCLI {
		t.Fatalf("落点应挂起 suspendWhy=agent-cli，got status=%s why=%s", run.Status, run.SuspendWhy)
	}
	foundSpawn := false
	for _, h := range run.History {
		if h.On == EdgeAgentCLISpawn && h.To == "Analyzing" {
			foundSpawn = true
		}
	}
	if !foundSpawn {
		t.Fatalf("无 agentcli-spawn 落点行：%+v", run.History)
	}
	// 启动派发在锁外 goroutine——轮询等投影入库（不 sleep 运行环，nested_test 同款）。
	var sp AgentCLISpawnState
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sp = log.State()
		if sp.Spawned >= 1 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if sp.Spawned != 1 || len(sp.Records) != 1 {
		t.Fatalf("启动投影应 1 条，got spawned=%d records=%d", sp.Spawned, len(sp.Records))
	}
	rec := sp.Records[0]
	if rec.Run != run.Run || rec.Node != "cli-agent" || rec.Provider != "openai-cli" {
		t.Fatalf("投影字段不符：%+v", rec)
	}
	// 单飞幂等：同 run 同节点重复受理=不新增。
	log.SpawnAgentCLI(run, NodeView{Name: "cli-agent", Phase: "Analyzing", Provider: "openai-cli"})
	if log.State().Spawned != 1 {
		t.Fatalf("单飞失效——重复受理应 noop")
	}
}

// ②' OpenAICLISpawns 缺席=零翻转：openai-cli 形态节点照旧纯查表推进不挂起。
func TestAgentCLINilSpawnerZeroFlip(t *testing.T) {
	r := newAgentCLIRunLog(t, nil)
	r.StartRun(TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", DedupKey: "agentcli-test:1", ReceivedAt: time.Now(),
		Route: "workflows/agentcli-wf", Owner: "core",
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "agentcli-wf"})
	r.Advance()
	r.Advance()
	st := r.State()
	if st.Runs[0].Status == RunSuspended && st.Runs[0].SuspendWhy == SuspendAgentCLI {
		t.Fatalf("Spawner 缺席仍挂起=零翻转被破坏")
	}
}

// ③ 完成续行：AgentCLISignal 落 agentcli-resume + 会话锚回填；decision 判断分叉命中即走。
func TestAgentCLISignalResumesWithSession(t *testing.T) {
	log := NewAgentCLISpawnLog(nil)
	r := newAgentCLIRunLog(t, log)
	r.StartRun(TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", DedupKey: "agentcli-test:1", ReceivedAt: time.Now(),
		Route: "workflows/agentcli-wf", Owner: "core",
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "agentcli-wf"})
	r.Advance()
	run := r.State().Runs[0]
	log.SpawnAgentCLI(run, NodeView{Name: "cli-agent", Phase: "Analyzing", Provider: "openai-cli"})
	// 会话锚同步回执（G-08：run 投影可见）。
	if !r.AttachAgentCLISessionID(run.Run, "session-cli-42") {
		t.Fatalf("会话锚回填失败")
	}
	if got := r.State().Runs[0].SessionID; got != "session-cli-42" {
		t.Fatalf("run.SessionID=%q 期望 session-cli-42", got)
	}
	// 完成信号续行。
	r.AgentCLISignal(TriggerRecord{Type: SignalAgentCLIDone, Involved: "Workflow/global/agentcli-wf"}, "session-cli-42")
	after := r.State().Runs[0]
	if after.Status != RunRunning || after.SuspendWhy != "" {
		t.Fatalf("完成信号后续行失败：status=%s why=%s", after.Status, after.SuspendWhy)
	}
	foundResume := false
	for _, h := range after.History {
		if h.On == EdgeAgentCLIResume && h.SessionID == "session-cli-42" {
			foundResume = true
		}
	}
	if !foundResume {
		t.Fatalf("无 agentcli-resume 行或会话锚缺席：%+v", after.History)
	}
	// 错误事件词=零作用（isAgentCLISignalType 闸）。
	r.AgentCLISignal(TriggerRecord{Type: "ServiceSessionCompleted", Involved: "Workflow/global/agentcli-wf"}, "x")
}

// ③' error 级完成信号=落 agentcli-error 行保持挂起。
func TestAgentCLISignalErrorKeepsSuspended(t *testing.T) {
	log := NewAgentCLISpawnLog(nil)
	r := newAgentCLIRunLog(t, log)
	r.StartRun(TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", DedupKey: "agentcli-test:1", ReceivedAt: time.Now(),
		Route: "workflows/agentcli-wf", Owner: "core",
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "agentcli-wf"})
	r.Advance()
	run := r.State().Runs[0]
	log.SpawnAgentCLI(run, NodeView{Name: "cli-agent", Phase: "Analyzing", Provider: "openai-cli"})
	r.AgentCLISignal(TriggerRecord{Type: SignalAgentCLIDone, Involved: "Workflow/global/agentcli-wf", Level: "error"}, "pid:9")
	after := r.State().Runs[0]
	if after.Status != RunSuspended {
		t.Fatalf("失败退出应保持挂起，got %s", after.Status)
	}
	foundErr := false
	for _, h := range after.History {
		if h.On == EdgeAgentCLIError {
			foundErr = true
		}
	}
	if !foundErr {
		t.Fatalf("无 agentcli-error 留痕行")
	}
}

func TestManualRespawnRequiresFailedAgentCLIAttempt(t *testing.T) {
	log := NewAgentCLISpawnLog(nil)
	runs := newAgentCLIRunLog(t, log)
	runs.StartRun(TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", DedupKey: "agentcli-manual-respawn", ReceivedAt: time.Now(),
		Route: "workflows/agentcli-wf", Owner: "core",
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "agentcli-wf"})
	runs.Advance()
	id := runs.State().Runs[0].Run
	for deadline := time.Now().Add(time.Second); log.State().Spawned != 1 && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	if log.State().Spawned != 1 {
		t.Fatal("the initial CLI session was not dispatched")
	}
	if outcome := runs.ManualResume(id, "respawn", "operator", ""); outcome.Applied {
		t.Fatal("an in-flight CLI session was dispatched again")
	}
	runs.AgentCLISignal(TriggerRecord{
		Type: SignalAgentCLIDone, TargetRun: id, Involved: "Workflow/global/agentcli-wf", Level: "error",
	}, "failed-session")
	if outcome := runs.ManualResume(id, "respawn", "operator", "provider retry"); !outcome.Applied {
		t.Fatalf("failed session could not be restarted: %s", outcome.Reason)
	}
	if outcome := runs.ManualResume(id, "respawn", "operator", ""); outcome.Applied {
		t.Fatal("a duplicate retry was accepted before the new session returned")
	}
	for deadline := time.Now().Add(time.Second); log.State().Spawned != 2 && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	if log.State().Spawned != 2 || runs.State().Runs[0].SuspendWhy != SuspendAgentCLI {
		t.Fatal("the retry must dispatch a new session on the same suspended run")
	}
}

// ④ 登录等待超时：显式失败终态「等待 openai 登录超时」（#299 不空等）+ 父 join 可达。
func TestAgentCLILoginTimeoutFailsRun(t *testing.T) {
	log := NewAgentCLISpawnLog(nil)
	r := newAgentCLIRunLog(t, log)
	r.StartRun(TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", DedupKey: "agentcli-test:1", ReceivedAt: time.Now(),
		Route: "workflows/agentcli-wf", Owner: "core",
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "agentcli-wf"})
	r.Advance()
	run := r.State().Runs[0]
	if !r.AgentCLILoginTimeout(run.Run, "cli-agent", "等待 openai 登录超时（20min 无完成信号——显式失败不空等）") {
		t.Fatalf("登录超时收口应命中 agent-cli 挂起 run")
	}
	after := r.State().Runs[0]
	if after.Status != RunFailed {
		t.Fatalf("登录超时应失败终态，got %s", after.Status)
	}
	found := false
	for _, h := range after.History {
		if h.On == EdgeAgentCLITimeout && strings.Contains(h.Note, "等待 openai 登录超时") {
			found = true
		}
	}
	if !found {
		t.Fatalf("无「等待 openai 登录超时」终态行：%+v", after.History)
	}
	// 终态后重复收口=noop。
	if r.AgentCLILoginTimeout(run.Run, "cli-agent", "again") {
		t.Fatalf("终态后重复收口应 false")
	}
}

// ④' 挂起超时闸：先重试一次（agentcli-retry 锚重新计时）→再挂失败终态。
func TestAgentCLISuspendTimeoutRetryThenFail(t *testing.T) {
	log := NewAgentCLISpawnLog(nil)
	r := newAgentCLIRunLog(t, log)
	r.StartRun(TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", DedupKey: "agentcli-test:1", ReceivedAt: time.Now(),
		Route: "workflows/agentcli-wf", Owner: "core",
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "agentcli-wf"})
	r.Advance()
	run := r.State().Runs[0]
	// 把末条起跑锚拨回 21min 前（触发阈值）。
	for i := len(run.History) - 1; i >= 0; i-- {
		if run.History[i].On == EdgeAgentCLISpawn {
			run.History[i].At = time.Now().Add(-21 * time.Minute).Format(time.RFC3339Nano)
			break
		}
	}
	r.ring[0].History = run.History
	if !agentCLISuspendedTooLong(r.ring[0].History, agentCLISuspendTimeout) {
		t.Fatalf("21min 前起跑锚应判超时")
	}
	r.Advance() // 超时闸：重试一次
	after := r.State().Runs[0]
	if after.Status != RunSuspended {
		t.Fatalf("重试一次应保持挂起，got %s", after.Status)
	}
	if agentCLIRetryCount(after.History) != 1 {
		t.Fatalf("应落一条 agentcli-retry 行")
	}
	// 重试锚刷新计时——不再超时；再拨回且重试预算尽 → 失败终态。
	for i := len(after.History) - 1; i >= 0; i-- {
		if after.History[i].On == EdgeAgentCLIRetry {
			after.History[i].At = time.Now().Add(-21 * time.Minute).Format(time.RFC3339Nano)
		}
	}
	r.ring[0].History = after.History
	r.Advance()
	final := r.State().Runs[0]
	if final.Status != RunFailed {
		t.Fatalf("重试后仍挂应失败终态，got %s", final.Status)
	}
	found := false
	for _, h := range final.History {
		if h.On == EdgeAgentCLITimeout {
			found = true
		}
	}
	if !found {
		t.Fatalf("无 agentcli-timeout 终态行")
	}
}

// ⑤ 桥不可达投影：RecordSpawnError 显式 failed（不写 started 空壳）；LoginURL 回填锚。
func TestAgentCLISpawnLogErrorAndLoginURL(t *testing.T) {
	log := NewAgentCLISpawnLog(nil)
	rec := log.Dispatch(AgentCLISpawnRecord{Run: 1, Node: "n", Status: SpawnAgentCLIStarted})
	if rec.Seq == 0 {
		t.Fatalf("受理失败")
	}
	if !log.AttachSession(rec.Seq, "", "https://auth.openai.com/device") {
		t.Fatalf("登录 URL 回填失败")
	}
	st := log.State()
	if st.Records[0].LoginURL == "" {
		t.Fatalf("LoginURL 未落投影")
	}
	// 终态翻词 + 迟到回执 noop。
	if _, _, ok := log.MarkCompleted(1, "n", SpawnAgentCLICompleted); !ok {
		t.Fatalf("终态翻词失败")
	}
	if _, _, ok := log.MarkCompleted(1, "n", SpawnAgentCLICompleted); ok {
		t.Fatalf("重复完成信号应 noop")
	}
	// 失败投影（无在途=直接落 failed）。
	err := log.RecordSpawnError(AgentCLISpawnRecord{Run: 2, Node: "n"}, "cli-absent", "exec: codex: not found")
	if err.Seq == 0 || err.Status != SpawnAgentCLIFailed || err.FailureEdge != "cli-absent" {
		t.Fatalf("失败投影形态不符：%+v", err)
	}
	// stale 收口解单飞锁。
	log.Dispatch(AgentCLISpawnRecord{Run: 3, Node: "n"})
	if !log.RetireStaleAgentCLISpawn(3, "n") {
		t.Fatalf("stale 收口失败")
	}
	log.SpawnAgentCLI(RunRecord{Run: 3}, NodeView{Name: "n", Phase: "P"}) // 重试启动不再被单飞吞
	if log.State().Spawned != 3 {
		t.Fatalf("stale 后重拉应受理（失败投影不计受理），spawned=%d", log.State().Spawned)
	}
}

func TestDetachedCLIRecoveryOnlyAfterRestore(t *testing.T) {
	store, err := runtimestore.Open("sqlite", "")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	log := NewAgentCLISpawnLog(nil)
	live := newAgentCLIRunLog(t, log)
	live.opts.Store = store
	live.StartRun(TriggerRecord{Seq: 1, Type: "GhIssueEvent", DedupKey: "restore-cli", ReceivedAt: time.Now(), Route: "workflows/agentcli-wf", Owner: "core"}, ExecutorBinding{Executor: ExecWorkflow, Target: "agentcli-wf"})
	live.Advance()
	id := live.State().Runs[0].Run
	for deadline := time.Now().Add(time.Second); log.State().Spawned != 1 && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	recoverCLI := func(r *RunLog) ManualOutcome {
		return r.ManualResume(id, "recover-detached", "operator", "prior worker exited")
	}
	if recoverCLI(live).Applied {
		t.Fatal("live spawn repeated")
	}
	opts := live.opts
	opts.OpenAICLISpawns = NewAgentCLISpawnLog(nil)
	restored := NewRunLog(&opts)
	if restored.ManualResume(id, "recover-detached", "operator", " ").Applied || restored.ManualResume(id, "respawn", "operator", "").Applied {
		t.Fatal("missing explicit recovery or note")
	}
	anchored := NewRunLog(&opts)
	if !anchored.AttachAgentCLISessionID(id, "session-1") || recoverCLI(anchored).Applied {
		t.Fatal("session anchor ignored")
	}
	if out := recoverCLI(restored); !out.Applied {
		t.Fatal(out.Reason)
	}
	if recoverCLI(restored).Applied {
		t.Fatal("duplicate recovery")
	}
}
