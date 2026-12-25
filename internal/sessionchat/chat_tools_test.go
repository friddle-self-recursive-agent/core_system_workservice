package sessionchat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type fakeChatTools struct{ ran []string }

func (f *fakeChatTools) Supports(name string) bool { return name == "context.find" }

func (f *fakeChatTools) Run(_ context.Context, name, _ string) (string, error) {
	f.ran = append(f.ran, name)
	return `{"count":1,"hits":[{"kind":"ServiceDesc","scope":"drama-novel","name":"drama-novel","score":22}]}`, nil
}

type stubTransport struct{ bodies []string }

func (s *stubTransport) RoundTrip(_ *http.Request) (*http.Response, error) {
	body := s.bodies[0]
	s.bodies = s.bodies[1:]
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// 2026-12-25 sc-20261224-142217-2830 回归：ChatMode 声明的只读工具必须真正下发并可执行
// （旧形态只发 ask_user_question——模型只能连环反问用户「从哪个入口读」）。
func TestChatToolLoopExecutesDeclaredReadOnlyTools(t *testing.T) {
	s := New(t.TempDir(), fakeObjects{content: strings.Replace(providerYAML, "%s", "https://example.test", 1)}, fakeSecrets{val: "fixture"})
	runner := &fakeChatTools{}
	s.ChatTools = runner
	s.Client = &http.Client{Transport: &stubTransport{bodies: []string{
		`{"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"c1","type":"function","function":{"name":"context_find","arguments":"{\"q\":\"drama-novel\"}"}}]}}]}`,
		`{"choices":[{"finish_reason":"stop","message":{"content":"已查证 drama-novel 在册"}}]}`,
	}}}
	mode := Mode{Name: ModeTalk, Enabled: true, Tools: []string{ToolContextFind}, Prompt: "核对后再答"}
	route := ModeRoute{Modes: []Mode{mode}}
	sess := &Session{ID: "tool-loop"}
	s.sessions()[sess.ID] = sess
	turn := &messageTurn{sess: sess, mode: route, decision: &ModeDecision{Mode: ModeTalk, Source: "fixed"}}
	reply, err := s.generateReply(context.Background(), turn, resolvedCfg{BaseURL: "http://stub", Model: "m"}, nil, "", &chatAsk{}, 1)
	if err != nil || reply == "" {
		t.Fatalf("reply %q err %v", reply, err)
	}
	if len(runner.ran) != 1 || runner.ran[0] != "context.find" {
		t.Fatalf("runner calls %v", runner.ran)
	}
	var callEvents, resultEvents int
	for _, ev := range sess.Events {
		if ev.Type == "tool/call" && ev.Data["name"] == "context.find" {
			callEvents++
		}
		if ev.Type == "tool/result" {
			resultEvents++
		}
	}
	if callEvents != 1 || resultEvents != 1 {
		t.Fatalf("tool events call=%d result=%d", callEvents, resultEvents)
	}
}

// 工具环不得改变 ask 问句挂起语义（问句回合照旧）。
func TestChatToolLoopKeepsAskSuspension(t *testing.T) {
	s := New(t.TempDir(), fakeObjects{content: strings.Replace(providerYAML, "%s", "https://example.test", 1)}, fakeSecrets{val: "fixture"})
	s.ChatTools = &fakeChatTools{}
	s.Client = &http.Client{Transport: &stubTransport{bodies: []string{
		`{"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"a1","type":"function","function":{"name":"ask_user_question","arguments":"{\"questions\":[{\"question\":\"选哪个？\"}]}"}}]}}]}`,
	}}}
	mode := Mode{Name: ModeTalk, Enabled: true, Tools: []string{ToolContextFind}}
	route := ModeRoute{Modes: []Mode{mode}}
	sess := &Session{ID: "ask-keep"}
	s.sessions()[sess.ID] = sess
	turn := &messageTurn{sess: sess, mode: route, decision: &ModeDecision{Mode: ModeTalk, Source: "fixed"}}
	var ask chatAsk
	reply, err := s.generateReply(context.Background(), turn, resolvedCfg{BaseURL: "http://stub", Model: "m"}, nil, "", &ask, 1)
	if err != nil || reply != "" {
		t.Fatalf("ask suspension broken: reply %q err %v", reply, err)
	}
	if len(ask.Questions) != 1 {
		t.Fatalf("ask not parsed: %+v", ask)
	}
}

type logOnly struct{ fakeChatTools }

func (*logOnly) Supports(name string) bool { return name == "log.read" }

func TestChatLogSchemaAvailability(t *testing.T) {
	s := &Service{ChatTools: &logOnly{}}
	schemas := s.chatToolSchemas([]string{"context.find", "log.read", "shell.exec"})
	if len(schemas) != 1 || !json.Valid(schemas[0]) || !strings.Contains(string(schemas[0]), `"name":"log_read"`) {
		t.Fatal(schemas)
	}
	for _, field := range []string{"run", "node", "service", "system", "involved", "workflow", "limit"} {
		if !strings.Contains(string(schemas[0]), `"`+field+`":`) {
			t.Fatal(field)
		}
	}
	if len(s.chatToolSchemas([]string{"context.find"})) != 0 {
		t.Fatal("unavailable tool was advertised")
	}
}

type reportReader struct {
	origin string
	reply  string
}

func (*reportReader) Supports(name string) bool { return name == "log.read" }
func (r *reportReader) Run(ctx context.Context, name, args string) (string, error) {
	r.origin = ChatOrigin(ctx)
	return r.reply, nil
}

func TestChatReportToolBudget(t *testing.T) {
	s := New(t.TempDir(), nil, nil)
	sess := &Session{ID: "test-origin"}
	r := &reportReader{reply: `{"text":"` + strings.Repeat("长", ChatToolResultClip) + `末尾"}`}
	s.ChatTools = r
	schemas := s.chatToolSchemas([]string{"log.read"})
	if len(schemas) != 1 || !json.Valid(schemas[0]) || !strings.Contains(string(schemas[0]), `"result"`) {
		t.Fatal("missing result schema")
	}
	call := chatToolCallRequest{ID: "read", Name: "log.read", Arguments: `{"run":1,"view":"result"}`}
	if got := s.runChatTool(t.Context(), sess, 1, call, "test"); got != r.reply || r.origin != sess.ID {
		t.Fatal("lost result or origin")
	}
	call.Arguments = `{"run":1}`
	if got := s.runChatTool(t.Context(), sess, 2, call, "test"); got == r.reply {
		t.Fatal("ordinary tool budget changed")
	}
}
