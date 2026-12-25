// agentcli_bridge_test.go —— openai CLI 启动桥机械锚（issue #324）：
//
//	① 登录 URL/会话锚回执随载荷透出到启动投影（AttachSession——G-08 sessionId 优先）；
//	② 登录等待超时扫描（LoginWaitOverdue）——超阈值显式收口成「等待 openai 登录超时」
//	   失败终态（#299 不空等），完成信号到达后清簿记不再重复收口；
//	③ CLI 缺席（桥不可达/宿主 502）→ 投影显式 failed
//	④ 完成信号→翻投影终态→转交 RunLog.AgentCLISignal 续行（会话锚随行）。
package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func agentCLITestRunDecl() string {
	return `apiVersion: core/v1
kind: Workflow
metadata: {name: cli-wf, scope: global}
spec:
  phases:
    - {name: idle, phase: Idle}
    - {name: cli-agent, phase: Analyzing, unit: agent, provider: openai-cli, model: gpt-5-codex, modelTier: high, refDocs: [concepts/agent.md], tools: [Read, Edit], permissionRole: role/x, contextPassing: {fields: [planItem]}}
    - {name: done, phase: Reporting}
  transitions:
    - {from: Idle, on: advance, to: Analyzing}
    - {from: Analyzing, on: advance, to: Reporting}
`
}

func newAgentCLIBridgeTestRun(t *testing.T, spawner workflow.AgentCLISpawner) *workflow.RunLog {
	t.Helper()
	return workflow.NewRunLog(&workflow.RunOptions{
		Specs: workflow.DocsSpecs{Lookup: func(name string) ([]byte, bool) {
			if name == "cli-wf" {
				return []byte(agentCLITestRunDecl()), true
			}
			return nil, false
		}},
		ParentDedupWindow: -1,
		OpenAICLISpawns:   spawner,
	})
}

// ① 登录回执 URL/会话锚随载荷透出+投影回填（httptest 模拟宿主 /agent-cli/spawn）。
func TestAgentCLIBridgeAttachLoginURLAndSession(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(buf)
		gotBody = string(buf)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"login-required","pid":77,"sessionId":"session-cli-1","loginUrl":"https://auth.openai.com/device","loginRequired":true}`))
	}))
	defer srv.Close()

	spawns := workflow.NewAgentCLISpawnLog(nil)
	b := newAgentCLIBridge(spawns, nil, srv.URL, nil)
	runs := newAgentCLIBridgeTestRun(t, b)
	b.runs = runs
	// 挂起一个 agent-cli run（StartRun 受理首步钩子直落 openai-cli 入口节点）。
	runs.StartRun(workflow.TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", DedupKey: "cli-bridge:1", ReceivedAt: time.Now(),
		Route: "workflows/cli-wf", Owner: "core",
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "cli-wf"})
	runs.Advance() // Idle → Analyzing（openai-cli 落点挂起）
	run := runs.State().Runs[0]
	if run.SuspendWhy != workflow.SuspendAgentCLI {
		t.Fatalf("受理首步应挂起 agent-cli，got %s", run.SuspendWhy)
	}
	node := workflow.NodeView{Name: "cli-agent", Phase: "Analyzing", Unit: "agent", Provider: workflow.ProviderOpenAICLI,
		Role: "role/x", ContextFields: []string{"planItem"}, Model: "gpt-5-codex", ModelTier: "high",
		RefDocs: []string{"concepts/agent.md"}, Tools: []string{"Read", "Edit"}}
	b.SpawnAgentCLI(run, node)
	// 异步桥：轮询等投影回执回填。
	deadline := time.Now().Add(2 * time.Second)
	var rec workflow.AgentCLISpawnRecord
	for time.Now().Before(deadline) {
		st := spawns.State()
		if len(st.Records) > 0 && st.Records[0].Session != "" {
			rec = st.Records[0]
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if rec.Session != "session-cli-1" || rec.LoginURL == "" {
		t.Fatalf("会话锚/登录 URL 未回填：%+v", rec)
	}
	// 载荷注入字段全在（需求 2：scheme 功能不缺角）。
	for _, key := range []string{"provider", "role", "context", "model", "modelTier", "refDocs", "refRules", "refTags", "tagRules", "tools"} {
		if !strings.Contains(gotBody, `"`+key+`"`) {
			t.Fatalf("载荷缺字段 %s：%s", key, gotBody)
		}
	}
	if !strings.Contains(gotBody, "involved") {
		t.Fatalf("载荷缺 involved 溯源锚：%s", gotBody)
	}
}

// ② 登录等待超时扫描→显式失败终态「等待 openai 登录超时」（#299 不空等）。
func TestAgentCLIBridgeLoginWaitOverdue(t *testing.T) {
	spawns := workflow.NewAgentCLISpawnLog(nil)
	b := newAgentCLIBridge(spawns, nil, "127.0.0.1:1", nil)
	runs := newAgentCLIBridgeTestRun(t, b)
	b.runs = runs
	b.loginTimeout = time.Millisecond // 测试收紧阈值
	runs.StartRun(workflow.TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", DedupKey: "cli-login:1", ReceivedAt: time.Now(),
		Route: "workflows/cli-wf", Owner: "core",
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "cli-wf"})
	runs.Advance() // Idle → Analyzing（openai-cli 落点挂起）
	run := runs.State().Runs[0]
	b.noteLoginWait(run.Run, "cli-agent")
	time.Sleep(3 * time.Millisecond)
	got := b.LoginWaitOverdue()
	if len(got) != 1 {
		t.Fatalf("超时应收口 1 条，got %d", len(got))
	}
	after := runs.State().Runs[0]
	if after.Status != workflow.RunFailed {
		t.Fatalf("登录超时应失败终态，got %s", after.Status)
	}
	found := false
	for _, h := range after.History {
		if h.On == workflow.EdgeAgentCLITimeout && strings.Contains(h.Note, "等待 openai 登录超时") {
			found = true
		}
	}
	if !found {
		t.Fatalf("无「等待 openai 登录超时」终态行")
	}
	// 完成信号清簿记：超时扫描不再重复收口。
	b.noteLoginWait(run.Run, "cli-agent")
	time.Sleep(3 * time.Millisecond) // 超过测试收紧的 1ms 阈值
	b.LoginWaitOverdue()             // 收口失败终态（run 已终态=noop）
	if len(b.loginWaits) != 0 {
		t.Fatalf("收口后簿记应清空，got %d", len(b.loginWaits))
	}
}

// ③ CLI 缺席（宿主桥不可达）→ 投影显式 failed（failureEdge=spawn-error）。
func TestAgentCLIBridgeSpawnUnreachableProjection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	addr := srv.URL
	srv.Close() // 主动关闭 → 连接被拒
	spawns := workflow.NewAgentCLISpawnLog(nil)
	b := newAgentCLIBridge(spawns, nil, addr, nil)
	runs := newAgentCLIBridgeTestRun(t, b)
	b.runs = runs
	runs.StartRun(workflow.TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", DedupKey: "cli-absent:1", ReceivedAt: time.Now(),
		Route: "workflows/cli-wf", Owner: "core",
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "cli-wf"})
	runs.Advance() // Idle → Analyzing（openai-cli 落点挂起）
	run := runs.State().Runs[0]
	node := workflow.NodeView{Name: "cli-agent", Phase: "Analyzing", Unit: "agent", Provider: workflow.ProviderOpenAICLI,
		Role: "role/x", ContextFields: []string{"planItem"}, Model: "gpt-5-codex", ModelTier: "high",
		RefDocs: []string{"concepts/agent.md"}, Tools: []string{"Read", "Edit"}}
	b.SpawnAgentCLI(run, node)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := spawns.State()
		if len(st.Records) > 0 && st.Records[0].Status == workflow.SpawnAgentCLIFailed {
			if st.Records[0].FailureEdge != "spawn-error" {
				t.Fatalf("failureEdge=%q 期望 spawn-error", st.Records[0].FailureEdge)
			}
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("CLI 缺席未落显式 failed 投影：%+v", spawns.State())
}

// ④ 完成信号→翻投影终态→RunLog.AgentCLISignal 续行（会话锚随行）。
func TestAgentCLIBridgeCompletionSignalResumes(t *testing.T) {
	spawns := workflow.NewAgentCLISpawnLog(nil)
	b := newAgentCLIBridge(spawns, nil, "127.0.0.1:1", nil)
	runs := newAgentCLIBridgeTestRun(t, b)
	b.runs = runs
	runs.StartRun(workflow.TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", DedupKey: "cli-done:1", ReceivedAt: time.Now(),
		Route: "workflows/cli-wf", Owner: "core",
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "cli-wf"})
	runs.Advance() // Idle → Analyzing（openai-cli 落点挂起）
	run := runs.State().Runs[0]
	b.spawns.Dispatch(workflow.AgentCLISpawnRecord{Run: run.Run, Node: "cli-agent", Phase: "Analyzing", Status: workflow.SpawnAgentCLIStarted})
	b.spawns.AttachSession(1, "session-cli-9", "")
	b.AgentCLISignal(workflow.TriggerRecord{
		Type: workflow.SignalAgentCLIDone, Involved: "Workflow/global/cli-wf", Level: "info",
	}, "")
	after := runs.State().Runs[0]
	if after.Status != workflow.RunRunning {
		t.Fatalf("完成信号应续行，got %s", after.Status)
	}
	found := false
	for _, h := range after.History {
		if h.On == workflow.EdgeAgentCLIResume && h.SessionID == "session-cli-9" {
			found = true
		}
	}
	if !found {
		t.Fatalf("续行行未回填会话锚：%+v", after.History)
	}
}

// ⑤ #545 迟到失败回执不楔死单飞锁：run 已终态（attempt 不再可登记产物）时 RecordArtifact
// 失败 → 投影按本 seq 收口（不再留 started 空壳吞掉后续同 run+node 重派）。
func TestAgentCLIBridgeLateFailureClosesProjection(t *testing.T) {
	spawns := workflow.NewAgentCLISpawnLog(nil)
	b := newAgentCLIBridge(spawns, nil, "127.0.0.1:1", nil)
	runs := newAgentCLIBridgeTestRun(t, b)
	b.runs = runs
	runs.StartRun(workflow.TriggerRecord{
		Seq: 1, Type: "GhIssueEvent", DedupKey: "cli-late:1", ReceivedAt: time.Now(),
		Route: "workflows/cli-wf", Owner: "core",
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "cli-wf"})
	runs.Advance() // Idle → Analyzing（openai-cli 落点挂起）
	run := runs.State().Runs[0]
	rec := b.spawns.Dispatch(workflow.AgentCLISpawnRecord{Run: run.Run, Node: "cli-agent", Phase: "Analyzing", Status: workflow.SpawnAgentCLIStarted, At: time.Now()})
	if rec.Seq == 0 {
		t.Fatalf("启动投影受理失败")
	}
	// run 先被登录超时收口成终态（RecordArtifact 对非 agent-cli 挂起 run 一律拒绝）。
	if !runs.AgentCLILoginTimeout(run.Run, "cli-agent", "等待 openai 登录超时") {
		t.Fatalf("登录超时收口应命中")
	}
	// 迟到失败回执（b.local 缺席=走投影收口与直发信号路径）。
	b.failConnectorAgent(run, workflow.NodeView{Name: "cli-agent", Phase: "Analyzing"}, eventpub.Request{
		Type: workflow.SignalAgentCLIDone, Run: run.Run, Involved: "Workflow/global/cli-wf",
		DedupKey: fmt.Sprintf("agent-cli:%d:%s:%d", run.Run, "cli-agent", rec.Seq),
	}, "迟到失败回执")
	st := spawns.State()
	last := st.Records[len(st.Records)-1]
	if last.Seq != rec.Seq || last.Status != workflow.SpawnAgentCLIFailed {
		t.Fatalf("迟到失败回执应按本 seq 收口投影（failed），got seq=%d status=%s", last.Seq, last.Status)
	}
	// 单飞解除：同 run+node 可重新受理。
	if again := spawns.Dispatch(workflow.AgentCLISpawnRecord{Run: run.Run, Node: "cli-agent", Status: workflow.SpawnAgentCLIStarted}); again.Seq == 0 {
		t.Fatalf("单飞未解除——重派会被吞")
	}
}
