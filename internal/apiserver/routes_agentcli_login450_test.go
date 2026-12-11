// routes_agentcli_login450_test.go —— #450 G1 登录引导/代录端点直测：读面投影（缺席
// 诚实 {active:false}）、代录成功（零回显零 key）、代录失败（显式 409+引导态保持）、
// 代录面缺席（405 代际判别器）。
package apiserver

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func loginGuideFixture(t *testing.T) (*httptest.Server, *workflow.RunLog, int64) {
	t.Helper()
	rawSch, err := os.ReadFile(filepath.Join("..", "setup", "default_scheme.yaml"))
	if err != nil {
		t.Fatalf("读取 default_scheme.yaml: %v", err)
	}
	sch, err := scheme.Load(rawSch)
	if err != nil {
		t.Fatalf("载入 default_scheme.yaml: %v", err)
	}
	repo, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	rtStore, err := runtimestore.Open("sqlite", filepath.Join(t.TempDir(), "rt.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rtStore.Close() })
	bus := eventbus.NewBus(nil)
	hub := workflow.NewTriggerHub(nil)
	runs := workflow.NewRunLog(&workflow.RunOptions{Store: rtStore})
	hub.BindRuns(runs)
	detach := hub.AttachDispatch(bus, sch.Spec.Dispatch)
	t.Cleanup(detach)
	pub := &eventpub.Publisher{Sch: sch, Bus: bus, Perm: &permission.System{}}

	out := runs.StartRunOutcome(workflow.TriggerRecord{
		Seq: 1, EventID: "ev-seed-450", Type: "DocApplied", DedupKey: "apply:guide:450",
		ReceivedAt: time.Now(), Route: "workflows/guide", Owner: "global",
	}, workflow.ExecutorBinding{Executor: workflow.ExecWorkflow, Target: "wf-guide"})
	runID := out.RunID
	// agent-cli 挂起态（宿主 loginRequired 回执前置态——run 落 provider=openai-cli 节点）
	// + 登录引导态。
	runs.SuspendForAgentCLI(runID)
	runs.EnterAgentCLILoginGuide(runID, "https://auth.example.com/authorize", "secret:cored-openai-apikey", "OAuth 需浏览器回调")

	return httptest.NewServer(New(sch, repo, nil, nil, hub, runs, nil, nil, pub)), runs, runID
}

// ① 读面：缺席 run={active:false}（诚实缺席不编造）；在册 run 投影 kind/loginUrl/secretRef。
func TestAgentCLILoginGuideReadFace(t *testing.T) {
	ts, runs, runID := loginGuideFixture(t)
	t.Cleanup(ts.Close)

	resp, err := http.Get(ts.URL + "/v1/workflows/runs/999/agent-cli-login")
	if err != nil {
		t.Fatal(err)
	}
	var absent map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&absent)
	resp.Body.Close()
	if absent["active"] != false {
		t.Fatalf("缺席 run 应 {active:false}: %v", absent)
	}

	resp2, err := http.Get(ts.URL + "/v1/workflows/runs/999/agent-cli-login")
	_ = resp2
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()

	resp3, err := http.Get(ts.URL + "/v1/workflows/runs/0/agent-cli-login")
	if err != nil {
		t.Fatal(err)
	}
	resp3.Body.Close()

	resp4, err := http.Get(ts.URL + "/v1/workflows/runs/" + runNumStr(runID) + "/agent-cli-login")
	if err != nil {
		t.Fatal(err)
	}
	var g map[string]any
	_ = json.NewDecoder(resp4.Body).Decode(&g)
	resp4.Body.Close()
	if g["active"] != true || g["kind"] != "agentcli-login" || g["loginUrl"] != "https://auth.example.com/authorize" || g["secretRef"] != "secret:cored-openai-apikey" {
		t.Fatalf("引导态投影不符: %v", g)
	}
	_ = runs
}

// ② 代录成功：受理即吞值——回执与 GET 引导态都零 key；引导态解除。
func TestAgentCLIKeyRecordEndpointSuccess(t *testing.T) {
	ts, runs, runID := loginGuideFixture(t)
	t.Cleanup(ts.Close)
	rec := &workflow.AgentCLILoginRecorder{
		SetSecret: func(name, value string) error { return nil },
		Probe:     func(string) error { return nil }, // 探活恒绿（测试桩——首探即绿）
		Login:     func(key string) error { return nil },
	}
	// 重建服务器注入 recorder（fixture 服务器未带——单测直接构造第二个 server）。
	sch, _ := scheme.Load(mustRead(t, filepath.Join("..", "setup", "default_scheme.yaml")))
	repo, _ := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	t.Cleanup(func() { _ = repo.Close() })
	rtStore, _ := runtimestore.Open("sqlite", filepath.Join(t.TempDir(), "rt2.db"))
	t.Cleanup(func() { _ = rtStore.Close() })
	bus := eventbus.NewBus(nil)
	hub := workflow.NewTriggerHub(nil)
	hub.BindRuns(runs)
	t.Cleanup(hub.AttachDispatch(bus, sch.Spec.Dispatch))
	pub := &eventpub.Publisher{Sch: sch, Bus: bus, Perm: &permission.System{}}
	ts2 := httptest.NewServer(New(sch, repo, nil, nil, hub, runs, nil, nil, pub, WithAgentCLILoginRecorder(rec)))
	t.Cleanup(ts2.Close)

	body, _ := json.Marshal(map[string]any{"apiKey": "sk-test-abc123"})
	resp, err := http.Post(ts2.URL+"/v1/workflows/runs/"+runNumStr(runID)+"/agent-cli-login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw := readAll(t, resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("代录成功应 200，得 %d: %s", resp.StatusCode, raw)
	}
	if strings.Contains(raw, "sk-test-abc123") {
		t.Fatalf("回执泄漏 key（受理即吞值红线）: %s", raw)
	}
	// 引导态解除（探活绿→清态）。
	g, ok := runs.AgentCLILoginGuide(runID)
	if ok {
		t.Fatalf("代录成功后引导态未清: %+v", g)
	}
}

// ③ 代录失败：显式 409+因由透出+引导态保持（不冒充已登录）。
func TestAgentCLIKeyRecordEndpointFailure(t *testing.T) {
	_, runs, runID := loginGuideFixture(t)
	sch, _ := scheme.Load(mustRead(t, filepath.Join("..", "setup", "default_scheme.yaml")))
	repo, _ := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, nil, "")
	t.Cleanup(func() { _ = repo.Close() })
	rtStore, _ := runtimestore.Open("sqlite", filepath.Join(t.TempDir(), "rt3.db"))
	t.Cleanup(func() { _ = rtStore.Close() })
	bus := eventbus.NewBus(nil)
	hub := workflow.NewTriggerHub(nil)
	hub.BindRuns(runs)
	t.Cleanup(hub.AttachDispatch(bus, sch.Spec.Dispatch))
	pub := &eventpub.Publisher{Sch: sch, Bus: bus, Perm: &permission.System{}}
	rec := &workflow.AgentCLILoginRecorder{
		SetSecret: func(string, string) error { return nil },
		Probe:     func(string) error { return errTestProbe },
		Login:     func(string) error { return errTestLogin },
	}
	ts := httptest.NewServer(New(sch, repo, nil, nil, hub, runs, nil, nil, pub, WithAgentCLILoginRecorder(rec)))
	t.Cleanup(ts.Close)

	body, _ := json.Marshal(map[string]any{"apiKey": "sk-bad"})
	resp, err := http.Post(ts.URL+"/v1/workflows/runs/"+runNumStr(runID)+"/agent-cli-login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	raw := readAll(t, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("代录失败应 409 显式因由，得 %d: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(raw, "codex login") {
		t.Fatalf("失败因由未透出: %s", raw)
	}
	if _, still := runs.AgentCLILoginGuide(runID); !still {
		t.Fatalf("失败后引导态被清——不静默冒充已登录口径破坏")
	}
}

// ④ 代录面缺席：405 代际判别器（RunLog 实现了 face，但 recorder 未装配=路径②缺席）。
func TestAgentCLIKeyRecordEndpointAbsent(t *testing.T) {
	ts, _, runID := loginGuideFixture(t)
	t.Cleanup(ts.Close)
	body, _ := json.Marshal(map[string]any{"apiKey": "sk-x"})
	resp, err := http.Post(ts.URL+"/v1/workflows/runs/"+runNumStr(runID)+"/agent-cli-login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("代录面缺席应 405，得 %d", resp.StatusCode)
	}
}

var (
	errTestProbe = errStub("not logged in")
	errTestLogin = errStub("codex login 退出非零")
)

type errStub string

func (e errStub) Error() string { return string(e) }

func runNumStr(n int64) string { b, _ := json.Marshal(n); return string(b) }

func jsonInt(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func readAll(t *testing.T, r ioReader) string {
	t.Helper()
	buf := &bytes.Buffer{}
	_, _ = buf.ReadFrom(r)
	return buf.String()
}

type ioReader interface{ Read([]byte) (int, error) }
