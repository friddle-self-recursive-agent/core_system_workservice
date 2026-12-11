// agentcli_guide450_test.go —— #450 G1 登录引导态与 API-key 代录通路（纯引擎面直测）：
// 挂起词形、代录清态复位、探活转绿重探、失败显式因由（引导态保持）、公开面投影缺席诚实。
package workflow

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func newGuideTestRun(t *testing.T) (*RunLog, int64) {
	t.Helper()
	r := NewRunLog(nil)
	r.StartRun(TriggerRecord{
		Seq: 1, EventID: "ev-seed", Type: "DocApplied", DedupKey: "apply:guide:1",
		ReceivedAt: time.Now(), Route: "workflows/guide", Owner: "global",
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "wf-guide"})
	r.mu.Lock()
	run := r.ring[len(r.ring)-1].Run
	r.mu.Unlock()
	return r, run
}

// ① 宿主 loginRequired 回执 → 引导态挂起：kind=agentcli-login、gap 带 secretRef、
// auth-terminal 投递带 loginUrl；非 agent-cli 挂起态=零作用。
func TestEnterAgentCLILoginGuide(t *testing.T) {
	r, run := newGuideTestRun(t)
	// 非 agent-cli 挂起 → 零作用（审批/其他挂起不被登录引导吞掉）。
	if r.EnterAgentCLILoginGuide(run, "https://auth.example.com/x", "secret:k", "hint") {
		t.Fatalf("非 agent-cli 挂起态被引导态吞掉——诚实口径破坏")
	}
	// 挂 agent-cli 挂起态（模拟 run 落 provider=openai-cli 节点）。
	r.SuspendForAgentCLI(run)
	if !r.EnterAgentCLILoginGuide(run, "https://auth.example.com/x", "secret:cored-openai-apikey", "OAuth 需浏览器回调") {
		t.Fatalf("agent-cli 挂起态挂引导态失败")
	}
	g, ok := r.AgentCLILoginGuide(run)
	if !ok {
		t.Fatalf("引导态读面缺席（挂起后应可读）")
	}
	if g.Kind != AgentCLILoginGuideKind || len(g.Gaps) != 1 || g.Gaps[0].SecretRef != "secret:cored-openai-apikey" {
		t.Fatalf("引导态词形不符: %+v", g)
	}
	if g.AuthTerminal == nil || g.AuthTerminal.URL != "https://auth.example.com/x" {
		t.Fatalf("auth-terminal 投递缺席/URL 不符: %+v", g.AuthTerminal)
	}
	// 干预留痕在案（auth-terminal 词形）。
	r.mu.Lock()
	idx := r.indexOfRunLocked(run)
	rg := &r.ring[idx]
	found := false
	for _, iv := range rg.Interventions {
		if iv.Kind == InterventionAuthTerminal && iv.URL == "https://auth.example.com/x" {
			found = true
		}
	}
	r.mu.Unlock()
	if !found {
		t.Fatalf("auth-terminal 干预留痕缺席")
	}
}

// ② API-key 代录成功路径：探活红→代录→探活绿→清态+复位 running（下拍 advance 重拉）。
func TestAgentCLIKeyRecordSuccess(t *testing.T) {
	r, run := newGuideTestRun(t)
	r.SuspendForAgentCLI(run)
	r.EnterAgentCLILoginGuide(run, "https://auth.example.com/x", "secret:cored-openai-apikey", "")

	probeN, loginN := 0, 0
	probe := func(string) error {
		probeN++
		if probeN < 2 { // 首探红（未登录），代录后转绿
			return errors.New("not logged in")
		}
		return nil
	}
	login := func(key string) error {
		loginN++
		if key == "" {
			t.Fatalf("代录收到空 key")
		}
		return nil
	}
	ok, err := r.AgentCLIKeyRecord(run, "secret:cored-openai-apikey", probe, login)
	if err != nil || !ok {
		t.Fatalf("代录失败: ok=%v err=%v", ok, err)
	}
	if loginN != 1 {
		t.Fatalf("代录执行次数=%d（应为 1）", loginN)
	}
	if _, still := r.AgentCLILoginGuide(run); still {
		t.Fatalf("代录成功后引导态未清——run 会卡引导态")
	}
	r.mu.Lock()
	st := r.ring[r.indexOfRunLocked(run)]
	if st.Status != RunRunning {
		t.Fatalf("代录成功后 run 未复位 running: %v", st.Status)
	}
	r.mu.Unlock()
}

// ③ 代录失败显式因由：loginFunc 报错 → 引导态保持、err 非nil（不冒充已登录）。
func TestAgentCLIKeyRecordFailureKeepsGuide(t *testing.T) {
	r, run := newGuideTestRun(t)
	r.SuspendForAgentCLI(run)
	r.EnterAgentCLILoginGuide(run, "https://auth.example.com/x", "secret:cored-openai-apikey", "")

	ok, err := r.AgentCLIKeyRecord(run, "secret:cored-openai-apikey",
		func(string) error { return errors.New("not logged in") },
		func(string) error { return errors.New("codex login 退出非零：invalid api key") })
	if ok || err == nil {
		t.Fatalf("代录失败未显式上报——#299 不空等口径破坏 (ok=%v)", ok)
	}
	if !strings.Contains(err.Error(), "codex login") {
		t.Fatalf("失败因由未透传: %v", err)
	}
	if _, still := r.AgentCLILoginGuide(run); !still {
		t.Fatalf("失败后引导态被清——不静默冒充已登录口径破坏")
	}
}

// ④ 路径①重探面：探活转绿=解除+复位；探针缺席=零作用（不冒充可重探）。
func TestAgentCLIResumeIfLoggedIn(t *testing.T) {
	r, run := newGuideTestRun(t)
	r.SuspendForAgentCLI(run)
	r.EnterAgentCLILoginGuide(run, "https://auth.example.com/x", "secret:cored-openai-apikey", "")

	// 探针缺席=零作用。
	if r.AgentCLIResumeIfLoggedIn(run, nil) {
		t.Fatalf("探针缺席却解除——不冒充可重探口径破坏")
	}
	// 探活仍红=不解除。
	if r.AgentCLIResumeIfLoggedIn(run, func(string) error { return errors.New("not logged in") }) {
		t.Fatalf("探活红却解除——判定破坏")
	}
	// 探活转绿=解除。
	if !r.AgentCLIResumeIfLoggedIn(run, func(string) error { return nil }) {
		t.Fatalf("探活绿未解除")
	}
	if _, still := r.AgentCLILoginGuide(run); still {
		t.Fatalf("重探解除后引导态未清")
	}
	r.mu.Lock()
	if st := r.ring[r.indexOfRunLocked(run)]; st.Status != RunRunning {
		t.Fatalf("重探解除后 run 未复位 running: %v", st.Status)
	}
	r.mu.Unlock()
}

// ⑤ 探活锚在案判据：guidedResolved 对无 secretRef 的 gap=人工面缺口不自动解除（既有
// 口径复用不漂移）；挂起超时闸词形不受引导态影响（超时照常收口——#324 词形不变）。
func TestGuideTimeoutWordformUnchanged(t *testing.T) {
	r, run := newGuideTestRun(t)
	r.mu.Lock()
	idx := r.indexOfRunLocked(run)
	rg := &r.ring[idx]
	rg.Status, rg.SuspendWhy = RunSuspended, SuspendAgentCLI
	rg.History = append(rg.History, HistoryRow{From: "Designing", To: "Designing", On: EdgeAgentCLISpawn, At: stampNano(time.Now().Add(-25 * time.Minute))})
	r.mu.Unlock()
	r.EnterAgentCLILoginGuide(run, "https://auth.example.com/x", "", "")
	// 引导态挂着，但超时闸兜底照常落失败终态（Note=登录超时因由——词形不变）。
	if !r.AgentCLILoginTimeout(run, "Executing", "等待 openai 登录超时") {
		t.Fatalf("引导态吞掉登录超时收口——#324 词形漂移")
	}
	r.mu.Lock()
	st := r.ring[r.indexOfRunLocked(run)]
	r.mu.Unlock()
	if st.Status != RunFailed {
		t.Fatalf("登录超时未落失败终态: %v", st.Status)
	}
}
