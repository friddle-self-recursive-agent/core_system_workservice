package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/secretstore"
)

func TestChatCredentialIsLimitedToAuthenticatedRunGap(t *testing.T) {
	secrets, err := secretstore.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = secrets.Close() })
	run := workflow.RunRecord{
		Run: 42, SessionID: "host-session", Owner: "global", Status: workflow.RunSuspended,
		Guided: &workflow.GuidedState{Gaps: []workflow.GuidedGap{
			{Type: "auth", Name: "test", SecretRef: "secret:fixture-token", Action: scheme.GapActionInputSecret},
		}},
	}
	svc := sessionchat.New("", nil, nil)
	mux := http.NewServeMux()
	registerSessionChatModeRoutes(&deps{
		o: &options{chat: svc, secrets: secrets, perm: fixturePerm(t)}, applier: fakeWriteApplier{},
		runs: &relRuns{st: workflow.RunState{Runs: []workflow.RunRecord{run}}},
	}, mux)
	request := func(sid, ref string, authenticated bool) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/v1/sessions/"+sid+"/input-secret",
			strings.NewReader(`{"run":42,"secretRef":"`+ref+`","value":"this-is-a-fixture"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set(SubjectHeader, authHeader("test", "role/global/admin"))
		if authenticated {
			r = withSubjectSource(r, SubjectSourceSession)
		}
		mux.ServeHTTP(rec, r)
		return rec
	}
	for _, tc := range []struct {
		sid, ref      string
		authenticated bool
		want          int
	}{
		{"host-session", "secret:fixture-token", false, http.StatusUnauthorized},
		{"other-session", "secret:fixture-token", true, http.StatusConflict},
		{"host-session", "secret:unrelated", true, http.StatusConflict},
		{"host-session", "secret:fixture-token", true, http.StatusOK},
	} {
		rec := request(tc.sid, tc.ref, tc.authenticated)
		if rec.Code != tc.want || strings.Contains(rec.Body.String(), "this-is-a-fixture") {
			t.Fatalf("%+v: %d %s", tc, rec.Code, rec.Body)
		}
	}
	if got, err := secrets.Secret("fixture-token"); err != nil || got != "this-is-a-fixture" {
		t.Fatalf("secret was not persisted: %v", err)
	}
	svc.Lister = hostModeFixture{scope: "global"}
	if rec := request("host-session", "secret:fixture-token", true); rec.Code != http.StatusForbidden ||
		!strings.Contains(rec.Body.String(), "未启用凭据输入") {
		t.Fatalf("fixed talk mode did not gate credential input: %d %s", rec.Code, rec.Body)
	}

}

type hostModeFixture struct{ scope string }

func (f hostModeFixture) List(_ context.Context, kind, scope string) ([]*repository.Object, error) {
	if kind != "ChatMode" || scope != f.scope {
		return nil, nil
	}
	return []*repository.Object{{Name: "sales-chat", Content: []byte("spec: {mode: talk, enable: true, route: fixed}")}}, nil
}

func TestHostChatModeUsesTrustedRunScope(t *testing.T) {
	svc := sessionchat.New("", nil, nil)
	svc.Lister = hostModeFixture{scope: "sales"}
	d := &deps{o: &options{chat: svc}, runs: &relRuns{st: workflow.RunState{Runs: []workflow.RunRecord{
		{Run: 42, SessionID: "sales-session", Owner: "sales"},
	}}}}
	mux := http.NewServeMux()
	registerSessionChatModeRoutes(d, mux)
	req := httptest.NewRequest(http.MethodGet, "/v1/sessions/sales-session/chat-mode?scope=global", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"scope":"sales"`) ||
		!strings.Contains(rec.Body.String(), `"fixed":"talk"`) {
		t.Fatalf("mode route ignored trusted run scope: %d %s", rec.Code, rec.Body)
	}
}
