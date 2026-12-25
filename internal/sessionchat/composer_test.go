package sessionchat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type composerReader struct{ setupAgentReader }

func (c composerReader) Get(ctx context.Context, k, scope, name string) (*repository.Object, error) {
	if k == "Provider" {
		return new(policyObjects).Get(ctx, k, scope, name)
	}
	return c.setupAgentReader.Get(ctx, k, scope, name)
}

func TestComposerRecipientReferenceAndAttachment(t *testing.T) {
	s := New(t.TempDir(), composerReader{}, fakeSecrets{val: "fixture"})
	s.Provider = "does-not-exist"
	s.Composer = func(r *http.Request, sel Selection, refs []string) (References, error) {
		out := References{Allowed: []string{"Doc/orders/guide"}}
		for _, ref := range refs {
			if ref != "Agent/global/writer" {
				return out, errors.New("denied")
			}
			out.Sources = append(out.Sources, WorkflowSource{Ref: ref, Text: "source-in-model-only", Revision: "2"})
		}
		return out, nil
	}
	sess := &Session{ID: "abc", Title: "stable"}
	s.sessions()[sess.ID] = sess
	mux := http.NewServeMux()
	s.Register(mux)
	var got string
	s.postChatHook = func(ctx context.Context, c resolvedCfg, input map[string]any) (string, error) {
		messages := input["messages"].([]map[string]any)
		if strings.Contains(messages[0]["content"].(string), "source-in-model-only") {
			t.Error("reference elevated to system")
		}
		got = messages[1]["content"].(string)
		if c.Model != "probe-model" {
			t.Errorf("wrong model: %s", c.Model)
		}
		return "ok", nil
	}
	send := func(body io.Reader, typ string, code int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/v1/chat/sessions/abc/messages", body)
		req.Header.Set("Content-Type", typ)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != code {
			t.Fatalf("%d want %d, %s", w.Code, code, w.Body.String())
		}
	}
	send(strings.NewReader(`{"text":"hello","toAgent":"Agent/global/writer"}`), "application/json", 403)
	send(strings.NewReader(`{"text":"@{Doc/billing/secret}"}`), "application/json", 403)
	if len(sess.Events) != 0 {
		t.Fatal("denied turn persisted")
	}
	send(strings.NewReader(`{"text":"@{Agent/global/writer} @{Agent/global/writer} hello","toAgent":"Agent/global/writer"}`), "application/json", 200)
	if strings.Count(got, "source-in-model-only") != 1 || sess.AgentRef != "" {
		t.Fatalf("directed message leaked selection or lost reference: %s", got)
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	form.WriteField("requestId", "files-1")
	form.WriteField("selection", `{"agentRef":"Agent/global/writer","system":"orders","system_group":"retail"}`)
	form.WriteField("text", "检查附件 @{Agent/global/writer}")
	part, err := form.CreateFormFile("files", "report.txt")
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(part, "line-in-file")
	form.Close()
	send(&body, form.FormDataContentType(), 200)
	if sess.AgentRef != "Agent/global/writer" || sess.Scope != "orders" || !strings.Contains(got, "line-in-file") || !strings.Contains(got, "source-in-model-only") {
		t.Fatalf("attachment ignored selected agent or content: %s", got)
	}
	b, _ := json.Marshal(sess.Events)
	if strings.Contains(string(b), "source-in-model-only") || !strings.Contains(string(b), `"toAgent":"Agent/global/writer"`) {
		t.Fatalf("transcript metadata: %s", b)
	}
}

func TestComposerOverrideLastsOneTurn(t *testing.T) {
	s := New("", new(policyObjects), nil)
	s.Schemes = true
	s.Composer = func(*http.Request, Selection, []string) (References, error) { return References{}, nil }
	sess := &Session{ChatSchemeRef: "ChatScheme/global/ordinary"}
	r := httptest.NewRequest("POST", "/", nil)
	check := func(override, want string, ok bool) {
		t.Helper()
		turn := messageTurn{sess: sess, text: "hello"}
		w := httptest.NewRecorder()
		if s.prepareComposer(w, r, &turn, TurnOptions{SchemeOverride: override}) != ok || ok && turn.scheme != want {
			t.Fatalf("%s: %s %s", override, turn.scheme, w.Body.String())
		}
	}
	check("ChatModeScheme/global/default", "ChatModeScheme/global/default", true)
	check("", "ChatScheme/global/ordinary", true)
	check("ChatModeScheme/billing/other", "", false)
	check("WorkScheme/global/other", "", false)
	if _, err := mentionRefs(strings.Repeat("@{Doc/orders/x} ", 20)); err != nil {
		t.Fatal(err)
	}
}

func TestContinuationMetadataStaysWithToolCall(t *testing.T) {
	for _, tc := range []struct {
		label, value string
		enabled      bool
	}{{"normal", "opaque", true}, {"present-empty", "", true}, {"unsupported-tool", "continuation", false}} {
		t.Run(tc.label, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls == 1 {
					io.WriteString(w, strings.Replace(`{"choices":[{"finish_reason":"tool_calls","message":{"content":"checking","reasoning_content":"VALUE","tool_calls":[{"id":"c1","type":"function","function":{"name":"context_find","arguments":"{}"}}]}}]}`, "VALUE", tc.value, 1))
					return
				}
				var req struct{ Messages []map[string]any }
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				if len(req.Messages) != 4 {
					t.Errorf("split assistant turn: got %d messages", len(req.Messages))
				} else {
					a := req.Messages[2]
					if a["role"] != "assistant" || a["content"] != "checking" || a["reasoning_content"] != tc.value || a["tool_calls"] == nil || req.Messages[3]["tool_call_id"] != "c1" {
						t.Error("missing or misplaced continuation fields")
					}
				}
				io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"done"}}]}`)
			}))
			defer server.Close()
			svc := New("", nil, nil)
			if tc.enabled {
				svc.ChatTools = &fakeChatTools{}
			}
			sess := &Session{ID: "fixture"}
			reply, err := svc.completeTurn(context.Background(), resolvedCfg{BaseURL: server.URL, Model: "probe"}, "", "check", nil, []string{ToolContextFind}, sess, 1, nil)
			if err != nil || reply != "done" || calls != 2 {
				t.Fatalf("calls %d err %v", calls, err)
			}
			data, _ := json.Marshal(sess.Events)
			if strings.Contains(string(data), "reasoning_content") {
				t.Error("continuation leaked to transcript")
			}
		})
	}
}
