package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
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
	return []*repository.Object{{Name: "sales-chat", Content: []byte("spec: {mode: talk, enable: true, route: fixed, title: Sales Q&A, designRef: DesignDoc/core/chat-modes/sales-talk.md}")}}, nil
}

func TestHostChatModeUsesTrustedRunScope(t *testing.T) {
	svc := sessionchat.New("", nil, nil)
	svc.Lister = hostModeFixture{scope: "sales"}
	docs, err := docrepo.NewSet("core=" + designDocRepo(t, map[string]string{"chat-modes/sales-talk.md": "# Sales Q&A 独立设计"}))
	if err != nil {
		t.Fatal(err)
	}
	d := &deps{o: &options{chat: svc, designDocs: docs}, runs: &relRuns{st: workflow.RunState{Runs: []workflow.RunRecord{
		{Run: 42, SessionID: "sales-session", Owner: "sales"},
	}}}, objects: guideDesignFixture{}}
	mux := http.NewServeMux()
	registerSessionChatModeRoutes(d, mux)
	req := httptest.NewRequest(http.MethodGet, "/v1/sessions/sales-session/chat-mode?scope=global", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"scope":"sales"`) ||
		!strings.Contains(rec.Body.String(), `"fixed":"talk"`) {
		t.Fatalf("mode route ignored trusted run scope: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), `"designDocs"`) {
		t.Fatal("polled session response should not carry design document bodies")
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/sessions/sales-session/chat-mode?view=design", nil))
	var response struct {
		ChatMode    sessionchat.ModeRoute     `json:"chatMode"`
		DesignDocs  map[string]string         `json:"designDocs"`
		GuideDesign *setup.ProjectGuideDesign `json:"guideDesign"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &response) != nil {
		t.Fatalf("unable to read mode designs: %d %s", rec.Code, rec.Body)
	}
	if response.ChatMode.Scope != "sales" || response.ChatMode.Fixed != sessionchat.ModeTalk || response.ChatMode.Modes[0].Title != "Sales Q&A" {
		t.Fatalf("designs lost the session's scoped mode configuration: %+v", response.ChatMode)
	}
	for _, mode := range response.ChatMode.Modes {
		if strings.TrimSpace(response.DesignDocs[mode.Name]) == "" {
			t.Errorf("missing design document for %s", mode.Name)
		}
	}
	if response.DesignDocs["talk"] != "# Sales Q&A 独立设计" {
		t.Fatalf("scoped mode did not use its own design: %q", response.DesignDocs["talk"])
	}
	if guide := response.GuideDesign; guide == nil || !strings.Contains(guide.Scheme, "kind: Scheme") ||
		guide.Document != "# Guide design" || guide.Rules != "# Guide rules" {
		t.Fatalf("project guide did not return its stored design: %+v", guide)
	}
}

func TestGuideModeDesignAvailableBeforeSetup(t *testing.T) {
	svc := sessionchat.New("", nil, nil)
	d := &deps{o: &options{chat: svc, setup: &setup.Service{ProjectGuide: &setup.ProjectGuide{}}}}
	mux := http.NewServeMux()
	registerSessionChatModeRoutes(d, mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/chat/modes/design", nil))
	var response struct {
		GuideDesign *setup.ProjectGuideDesign `json:"guideDesign"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &response) != nil || response.GuideDesign == nil {
		t.Fatalf("the design must be readable before a project exists: %d %s", rec.Code, rec.Body)
	}
	if guide := response.GuideDesign; !strings.Contains(guide.Scheme, "name: project-guide") || guide.Document == "" || guide.Rules == "" {
		t.Fatalf("the bundled scheme and both documents must be present: %+v", guide)
	}
}

type guideDesignFixture struct{ hostModeFixture }

func (guideDesignFixture) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	if scope == "global" {
		var content string
		switch kind + "/" + name {
		case "Scheme/project-guide":
			content = "spec: {aspect: guide}"
		case "GuideDocument/project-guide":
			content = "spec: {markdown: '# Guide design'}"
		case "GuideDocument/project-guide-rules":
			content = "spec: {markdown: '# Guide rules'}"
		}
		if content != "" {
			raw := "apiVersion: core/v1\nkind: " + kind + "\nmetadata: {name: " + name + ", scope: global}\n" + content
			return &repository.Object{Content: []byte(raw)}, nil
		}
	}
	return nil, repository.ErrNotFound
}

type testCLILogin struct{ loginCount int }

func (*testCLILogin) LoginChallenge(r workflow.RunRecord) (string, bool) {
	return "https://auth.openai.com/device", r.Run == 42
}
func (t *testCLILogin) LoginWithKey(ctx context.Context, r workflow.RunRecord, key string) error {
	if key != "fixture-value" {
		return context.Canceled
	}
	t.loginCount++
	return nil
}
func TestChatCredentialCodexBoundToLoginAndNoResidue(t *testing.T) {
	secrets, err := secretstore.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = secrets.Close() })
	f := &testCLILogin{}
	runs := &relRuns{st: workflow.RunState{Runs: []workflow.RunRecord{{Run: 42, SessionID: "bound", Owner: "global", Status: workflow.RunSuspended, SuspendWhy: workflow.SuspendAgentCLI}}}}
	mux := http.NewServeMux()
	registerSessionChatModeRoutes(&deps{o: &options{chat: sessionchat.New("", nil, nil), cliLogin: f, secrets: secrets, perm: fixturePerm(t)}, applier: fakeWriteApplier{}, runs: runs}, mux)
	check := func(method, sid, path, body string, want int, auth bool) string {
		t.Helper()
		r := httptest.NewRequest(method, "/v1/sessions/"+sid+"/"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set(SubjectHeader, authHeader("test", "role/global/admin"))
		if auth {
			r = withSubjectSource(r, SubjectSourceSession)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want || strings.Contains(w.Body.String(), "fixture-value") {
			t.Fatalf("code %d expected %d", w.Code, want)
		}
		return w.Body.String()
	}
	if !strings.Contains(check("GET", "bound", "chat-mode", "", 200, true), "auth.openai.com") {
		t.Fatal("missing OAuth")
	}
	const body = `{"run":42,"secretRef":"secret:codex-login-42","value":"fixture-value"}`
	check("POST", "bound", "input-secret", body, 401, false)
	check("POST", "other", "input-secret", body, 409, true)
	check("POST", "bound", "input-secret", strings.Replace(body, "login-42", "login-43", 1), 409, true)
	check("POST", "bound", "input-secret", body, 200, true)
	runs.st.Runs[0].Status = workflow.RunRunning
	check("POST", "bound", "input-secret", body, 409, true)
	if rows, err := secrets.List(); err != nil || len(rows) != 0 || f.loginCount != 1 {
		t.Fatalf("stored=%d calls=%d err=%v", len(rows), f.loginCount, err)
	}
}

func TestTaskModeKeepsDeclaredReadTools(t *testing.T) {
	d := &deps{o: &options{}, objects: &fakeObjects{}}
	raw := `kind: ChatMode
metadata: {scope: global, name: chat-mode-task}
spec:
  mode: task
  enable: true
  designRef: DesignDoc/cored-builtin/chat-modes/task.md
  refRules: [DesignDoc/cored-builtin/concepts/rule.md]
  refDocs: [DesignDoc/cored-builtin/concepts/workflow.md]
  prompt: 核对任务范围
  tools: [context.find, run.read, event.read, log.read, ops.read, provider.read, secret.status, task.submit]
`
	if err := d.validateChatMode([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	if err := d.validateChatMode([]byte(strings.Replace(raw, "run.read", "unregistered.write", 1))); err == nil {
		t.Fatal("accepted unknown tool")
	}
}
