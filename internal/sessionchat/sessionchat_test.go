package sessionchat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type fakeObjects struct{ content string; err error }

func (f fakeObjects) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	if f.err != nil {
		return nil, f.err
	}
	if kind != "Provider" || name != "openai-default" {
		return nil, context.Canceled
	}
	return &repository.Object{Kind: kind, Scope: scope, Name: name, Content: []byte(f.content)}, nil
}

type fakeSecrets struct{ val string; err error }

func (f fakeSecrets) Secret(string) (string, error) { return f.val, f.err }

const providerYAML = `apiVersion: core/v1
kind: Provider
metadata:
  name: openai-default
  scope: global
spec:
  kind: llm
  auth:
    scheme: bearer
    secret:
      source: secret:provider-default-key
  config:
    baseUrl: %s
    defaultModel: probe-model
`

// 全链路：建档 → 发消息（真打一个假 OpenAI 端点）→ 转录两事件 → 清单可见。
func TestCreateSendTranscript(t *testing.T) {
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-test" {
			t.Errorf("Authorization 头不对：%q", got)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"装到第 5 步了"}}]}`))
	}))
	defer llm.Close()

	svc := New("", fakeObjects{content: strings.Replace(providerYAML, "%s", llm.URL, 1)}, fakeSecrets{val: "sk-test"})
	mux := http.NewServeMux()
	svc.Register(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/sessions", nil))
	if rec.Code != 200 {
		t.Fatalf("建档应 200，实得 %d：%s", rec.Code, rec.Body.String())
	}
	var created struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.SessionID == "" {
		t.Fatalf("建档没回 sessionId：%s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/sessions/"+created.SessionID+"/messages",
		strings.NewReader(`{"text":"装到哪了？"}`))
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("发消息应 200，实得 %d：%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/chat/sessions/"+created.SessionID, nil))
	var tr struct {
		Events []Event `json:"events"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &tr)
	if len(tr.Events) != 2 {
		t.Fatalf("应有两事件（user+assistant），实得 %d：%s", len(tr.Events), rec.Body.String())
	}
	if tr.Events[0].Type != "user/message" || tr.Events[1].Type != "assistant/message" {
		t.Fatalf("事件类型不符：%s / %s", tr.Events[0].Type, tr.Events[1].Type)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/chat/sessions", nil))
	var list struct {
		Items []map[string]any `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.Items) != 1 || list.Items[0]["id"] != created.SessionID {
		t.Fatalf("清单应含刚建的会话：%s", rec.Body.String())
	}
}

// 没有 Provider 时必须显式 503（不静默假装回复）。
func TestSendWithoutProviderIs503(t *testing.T) {
	svc := New("", fakeObjects{err: context.Canceled}, fakeSecrets{val: ""})
	mux := http.NewServeMux()
	svc.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/sessions", nil))
	var created struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/sessions/"+created.SessionID+"/messages",
		strings.NewReader(`{"text":"hi"}`)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("缺 Provider 应 503，实得 %d：%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Provider") {
		t.Fatalf("错误词形应点名 Provider：%s", rec.Body.String())
	}
}

// #232：会话目标对象绑定——POST 落绑定 → transcript/state/list 三面现读；kind 空=解除。
func TestSessionTargetBinding(t *testing.T) {
	svc := New("", fakeObjects{}, fakeSecrets{})
	mux := http.NewServeMux()
	svc.Register(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/sessions", nil))
	var created struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.SessionID == "" {
		t.Fatalf("建档没回 sessionId：%s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/sessions/"+created.SessionID+"/target",
		strings.NewReader(`{"kind":"Proposal","scope":"global","name":"daily-workflow","label":"每日流程提案"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("绑定应 200，实得 %d：%s", rec.Code, rec.Body.String())
	}
	var bound struct {
		Target *Target `json:"target"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &bound)
	if bound.Target == nil || bound.Target.Kind != "Proposal" || bound.Target.Name != "daily-workflow" {
		t.Fatalf("绑定回执不符：%s", rec.Body.String())
	}

	// transcript / state / list 三面同源可见（刷新/列表点击都不丢绑定）。
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/chat/sessions/"+created.SessionID, nil))
	if !strings.Contains(rec.Body.String(), `"kind":"Proposal"`) || !strings.Contains(rec.Body.String(), `"name":"daily-workflow"`) {
		t.Fatalf("转录面应含目标绑定：%s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/chat/sessions/"+created.SessionID+"/state", nil))
	if !strings.Contains(rec.Body.String(), `"target"`) || !strings.Contains(rec.Body.String(), `Proposal`) {
		t.Fatalf("state 面应含目标绑定：%s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/chat/sessions", nil))
	if !strings.Contains(rec.Body.String(), `daily-workflow`) {
		t.Fatalf("清单面应含目标绑定：%s", rec.Body.String())
	}

	// 解除绑定：kind 空 → target=null；GET 现读同值。
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/sessions/"+created.SessionID+"/target",
		strings.NewReader(`{"kind":""}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"target":null`) {
		t.Fatalf("解除绑定应回 target=null：%d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/chat/sessions/"+created.SessionID+"/target", nil))
	if !strings.Contains(rec.Body.String(), `"target":null`) {
		t.Fatalf("GET target 应为 null：%s", rec.Body.String())
	}
}
