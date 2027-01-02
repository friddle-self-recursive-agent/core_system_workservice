package sessionchat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/chatbridge"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type bridgeReader struct{ setupAgentReader }

func (o bridgeReader) Get(ctx context.Context, k, s, n string) (*repository.Object, error) {
	if k == "Provider" {
		return fakeObjects{content: fmt.Sprintf(providerYAML, "https://invalid.example")}.Get(ctx, k, s, n)
	}
	return o.setupAgentReader.Get(ctx, k, s, n)
}
func deliveryFixture(t *testing.T) (*Service, context.Context, chatbridge.Request) {
	t.Helper()
	svc := New(t.TempDir(), bridgeReader{}, fakeSecrets{val: "sample"})
	ctx := repository.WithDocumentAccess(t.Context(), "user/global/alice", func(_, a string) bool { return a == "read" })
	return svc, ctx, chatbridge.Request{Message: chatbridge.Message{Text: "前几版都处理了哪些问题"}, Key: "cb-sample", Agent: "Agent/global/support", Scope: "global", Session: "sc-cb-test", User: "alice"}
}

func TestChatBridgeModelAndTranscript(t *testing.T) {
	svc, ctx, r := deliveryFixture(t)
	tools := &fakeChatTools{}
	svc.ChatTools = tools
	svc.Client = &http.Client{Transport: &stubTransport{bodies: []string{
		`{"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"a","type":"function","function":{"name":"context_find","arguments":"{\"q\":\"catalog\"}"}}]}}]}`,
		`{"choices":[{"finish_reason":"stop","message":{"content":"已核对目录"}}]}`,
	}}}
	for range 2 {
		d, err := svc.AgentTurn(ctx, r)
		if err != nil || d.Answer != "已核对目录" || d.Action != "answer" {
			t.Fatal(d, err)
		}
		if err = svc.BridgeRecord(r, "done", d.Answer); err != nil {
			t.Fatal(err)
		}
	}
	if len(tools.ran) != 1 {
		t.Fatal(tools.ran)
	}
	restored := New(svc.Dir, bridgeReader{}, fakeSecrets{val: "sample"})
	got := restored.sessions()[r.Session]
	if got == nil || got.Creator != "user/global/alice" || got.AgentRef != r.Agent {
		t.Fatal("missing bound session")
	}
	counts := map[any]int{}
	for _, e := range got.Events {
		counts[e.Data["bridgePhase"]]++
	}
	if counts["input"] != 1 || counts["done"] != 1 {
		t.Fatal(counts)
	}
	if d, err := restored.AgentTurn(ctx, r); err != nil || d.Answer != "已核对目录" {
		t.Fatal(d, err)
	}
	r.User = "other"
	if _, err := svc.AgentTurn(ctx, r); err == nil {
		t.Fatal("accepted mismatched actor")
	}
	if err := svc.BridgeRecord(r, "done", "x"); err == nil {
		t.Fatal("accepted foreign owner")
	}
}
func TestChatBridgeActionAndRetry(t *testing.T) {
	svc, ctx, r := deliveryFixture(t)
	pub := &taskCapture{}
	svc.AttachChatTaskPublisher(pub)
	svc.Client = &http.Client{Transport: &stubTransport{bodies: []string{
		`{"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"stage","type":"function","function":{"name":"task_submit","arguments":"{\"text\":\"untrusted rewrite\"}"}}]}}]}`,
	}}}
	r.Text = "请安排同事处理这个变更"
	d, e := svc.AgentTurn(ctx, r)
	if e != nil || d.Action != "task" || d.Risk != "review" || pub.got != "" {
		t.Fatal(d, e, pub.got)
	}
	r.Key = "cb-retry"
	r.ReadRetry = true
	svc.postChatHook = func(_ context.Context, _ resolvedCfg, b map[string]any) (string, error) {
		data, _ := json.Marshal(b["tools"])
		if strings.Contains(string(data), "task_submit") || strings.Contains(string(data), "workflow_run") {
			t.Error("execution available on retry")
		}
		return "复核完成", nil
	}
	if d, e = svc.AgentTurn(ctx, r); e != nil || d.Answer != "复核完成" || pub.got != "" {
		t.Fatal(d, e, pub.got)
	}
}
func TestChatBridgePolicyAndClarification(t *testing.T) {
	p := turnToolPolicy{denied: []string{"log.read"}, delivery: &deliveryTurn{readOnly: true}}
	if tools := p.filter([]string{"log.read", "repository.history", ToolSandboxExec, ToolWebFetch, ToolFileWrite, ToolTaskSubmit, ToolWorkflowRun}); !slices.Equal(tools, []string{"repository.history"}) {
		t.Fatal(tools)
	}
	svc, ctx, r := deliveryFixture(t)
	svc.Client = &http.Client{Transport: &stubTransport{bodies: []string{
		`{"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"ask","type":"function","function":{"name":"ask_user_question","arguments":"{\"questions\":[{\"question\":\"Which?\",\"options\":[{\"label\":\"A\"}]}]}"}}]}}]}`,
	}}}
	d, e := svc.AgentTurn(ctx, r)
	if e != nil || !strings.Contains(d.Answer, "Which?") || !strings.Contains(d.Answer, "A") || waitingForAnswer(svc.sessions()[r.Session]) {
		t.Fatal(d, e)
	}
}

func TestChatBridgeWorkflowProposals(t *testing.T) {
	for _, tc := range []struct{ name, action string }{{"simple-task", "task"}, {"cored-bug-report", "bug"}, {"example", ""}} {
		d := &deliveryTurn{}
		i := &turnIntent{}
		_, err := d.propose(chatToolCallRequest{Name: ToolWorkflowRun, Arguments: fmt.Sprintf("{\"workflow\":%q}", tc.name)}, i)
		if err != nil || d.result.Action != tc.action || tc.action == "" && i.workflow != tc.name || tc.action != "" && d.result.Risk != "review" {
			t.Fatal(tc, d.result, err)
		}
	}
}
