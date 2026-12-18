package sessionchat

import (
	"context"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type setupAgentReader struct{}

func (setupAgentReader) Get(_ context.Context, k, s, n string) (*repository.Object, error) {
	if k != "Agent" {
		return nil, repository.ErrNotFound
	}
	return &repository.Object{Kind: k, Scope: s, Name: n, ResourceVersion: 2, Content: []byte("kind: Agent\nmetadata: {name: " + n + ", scope: global}\nspec: {runtime: codex, defaultProvider: Provider/global/codex, chatProvider: openai-default}\n")}, nil
}
func TestOnboardingNewSessionDefault(t *testing.T) {
	svc := New("", setupAgentReader{}, nil)
	svc.DefaultAgentRef = func(context.Context) string { return "Agent/global/setup-default" }
	mux := http.NewServeMux()
	svc.Register(mux)
	for req, agent := range map[string]string{`{}`: "setup-default", `{"agentRef":"Agent/global/other"}`: "other"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/v1/chat/sessions", strings.NewReader(req)))
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"agentRef":"Agent/global/`+agent+`"`) || !strings.Contains(w.Body.String(), `"agentProvider":"openai-default"`) {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
}
