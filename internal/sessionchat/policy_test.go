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

type policyObjects struct{ off bool }

func (p *policyObjects) Get(ctx context.Context, k, s, n string) (*repository.Object, error) {
	if k == "Provider" {
		return fakeObjects{content: strings.Replace(providerYAML, "%s", "https://example.invalid", 1)}.Get(ctx, k, s, n)
	}
	if k == "MemoryScheme" && p.off {
		return &repository.Object{ResourceVersion: 3, Content: []byte("kind: MemoryScheme\nmetadata: {scope: global, name: default}\nspec: {enabled: false, sources: [history], maxChars: 100, historyTurns: 1, ttlMinutes: 30}")}, nil
	}
	return nil, repository.ErrNotFound
}
func TestChatMemoryToggleInModelRequest(t *testing.T) {
	src := &policyObjects{}
	s := New("", src, fakeSecrets{val: "sk-test"})
	s.Schemes = true
	mux := http.NewServeMux()
	s.Register(mux)
	post := func(path, body string) string {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/sessions"+path, strings.NewReader(body)))
		if rec.Code != 200 {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	var session struct {
		ID string `json:"sessionId"`
	}
	if err := json.Unmarshal([]byte(post("", "{}")), &session); err != nil {
		t.Fatal(err)
	}
	s.sessions()[session.ID].Title = "test"
	var got string
	s.postChatHook = func(ctx context.Context, c resolvedCfg, input map[string]any) (string, error) {
		messages := input["messages"].([]map[string]any)
		if strings.Contains(messages[0]["content"].(string), "orange-73") {
			t.Error("history sent as system message")
		}
		got, _ = messages[1]["content"].(string)
		return "ok", nil
	}
	path := "/" + session.ID + "/messages"
	post(path, `{"text":"remember orange-73"}`)
	post(path, `{"text":"recall"}`)
	if !strings.Contains(got, "orange-73") {
		t.Fatal(got)
	}
	src.off = true
	post(path, `{"text":"last"}`)
	if got != "last" {
		t.Fatal(got)
	}
}
