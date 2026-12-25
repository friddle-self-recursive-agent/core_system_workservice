package setup

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/modelprovider"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type guideTransport func(*http.Request) (*http.Response, error)

func (f guideTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type guideKeys map[string]string

func (s guideKeys) Set(k, v string) error { s[k] = v; return nil }
func (s guideKeys) Secret(k string) (string, error) {
	if v, ok := s[k]; ok {
		return v, nil
	}
	return "", errors.New("missing")
}

type guideApply struct{ *fakeObjects }

func (a guideApply) Apply(_ context.Context, o *repository.Object, _ apply.Options) (*apply.Result, error) {
	a.rows[o.Kind] = append(a.rows[o.Kind], o)
	return &apply.Result{RV: 1}, nil
}
func sampleOnboarding(dir string) *ProjectGuide {
	repo := guideApply{&fakeObjects{rows: map[string][]*repository.Object{}}}
	s := New(filepath.Join(dir, "setup.json"), filepath.Join(dir, "scheme.yaml"), guideKeys{}, repo)
	s.Objects = repo
	s.Exec = &fakeExec{}
	g := &ProjectGuide{Setup: s, Path: filepath.Join(dir, "guide.json")}
	g.CheckDecision = func(_ context.Context, k, u, key string, save bool) error {
		if k != "typesafe" || !safeEndpoint(u) || key == "" {
			return errors.New("bad decision")
		}
		return nil
	}
	s.Client.Transport = guideTransport(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.String() {
		case "https://test.invalid/v1/models":
			if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer example-key" {
				return nil, errors.New("bad header")
			}
			body = `{"data":[{"id":"demo"},{"id":"demo"},{"id":"demo-2"}]}`
		case "https://test.invalid/v1/chat/completions":
			data, _ := io.ReadAll(r.Body)
			var request struct {
				Limit int `json:"max_tokens"`
			}
			if json.Unmarshal(data, &request) != nil || request.Limit < 512 {
				return nil, errors.New("not enough room for reasoning")
			}
			reply := "OK"
			if strings.Contains(string(data), "fio_market") {
				reply = `{"summary":"建议安装巡检流程与 GitHub 插件。","items":["daily-page-audit","connectops-gh","unexpected"]}`
			}
			if strings.Contains(string(data), "example-key") {
				return nil, errors.New("sent secret to model")
			}
			b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": reply}}}})
			body = string(b)
		case rawMarket + "fio_market/main/index.json":
			body = `{"items":[{"type":"template","origin":"builtin","name":"daily-page-audit","description":"每日巡检"},{"type":"connector","origin":"builtin","package":"github.com/friddle-self-recursive-agent/connectops-gh","name":"connectops-gh","description":"GitHub 插件"}]}`
		case templatesURL + "daily-page-audit.yaml":
			body = `apiVersion: core/v1
kind: Workflow
metadata: {name: daily-page-audit, scope: global}
spec: {enabled: true}`
		case githubURL + "provider-gh.yaml":
			body = `apiVersion: core/v1
kind: Provider
metadata: {name: gh, scope: global}
spec: {auth: {scheme: bearer}}`
		case githubURL + "workservice-gh.yaml":
			body = `apiVersion: core/v1
kind: WorkService
metadata: {name: gh, scope: global}
spec: {}`
		case githubURL + "connectorops-connectops-gh.yaml":
			body = `apiVersion: core/v1
kind: ConnectorOps
metadata: {name: connectops-gh, scope: global}
spec: {}`
		default:
			return nil, errors.New("unexpected destination")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	return g
}

func TestOnboardingHTTP(t *testing.T) {
	dir := t.TempDir()
	g := sampleOnboarding(dir)
	do := func(user, body string, code int) string {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "/v1/chat/guide/setup", strings.NewReader(body))
		g.ServeSetup(w, r, user)
		if w.Code != code || strings.Contains(w.Body.String(), "example-key") || strings.Contains(w.Body.String(), "dummy-private") {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	p := `"provider":{"baseUrl":"https://test.invalid/v1","model":"demo","apiKey":"example-key"}`
	do("a", `{"action":"models","provider":{"baseUrl":"http://test.invalid","apiKey":"example-key"}}`, 400)
	if got := do("a", `{"action":"models",`+p+`}`, 200); !strings.Contains(got, `["demo","demo-2"]`) {
		t.Fatal(got)
	}
	do("a", `{"action":"check",`+p+`}`, 200)
	do("a", `{"action":"decision","decision":{"kind":"typesafe","address":"https://test.invalid/jev","key":"example-key"}}`, 200)
	if g.Setup.schemeReady() || len(g.Setup.Secrets.(guideKeys)) > 0 {
		t.Fatal("premature writes")
	}
	do("a", `{"action":"initialize",`+p+`}`, 200)
	if !g.Setup.schemeReady() {
		t.Fatal("missing scheme")
	}
	do("a", `{"action":"check","existing":true,"provider":{"baseUrl":"https://untrusted.invalid"}}`, 200)
	do("a", `{"action":"recommend","goal":"password=longpassword","scale":"1"}`, 400)
	var plan onboardingPlan
	raw := do("a", `{"action":"recommend","goal":"巡检","scale":"3 台"}`, 200)
	if json.Unmarshal([]byte(raw), &plan) != nil || len(plan.Items) != 4 || strings.Contains(raw, "unexpected") {
		t.Fatal(raw)
	}
	if strings.Contains(do("b", "", 200), plan.Revision) {
		t.Fatal("plan leaked across users")
	}
	install := `{"action":"install","revision":"` + plan.Revision + `","selected":["redis","connectops-gh","daily-page-audit"]`
	do("a", install+`}`, 400)
	do("a", install+`,"answers":{"github":"dummy-private"}}`, 200)
	for deadline := time.Now().Add(3 * time.Second); ; {
		res := do("a", "", 200)
		if strings.Contains(res, `"stage":"done"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(res)
		}
		time.Sleep(10 * time.Millisecond)
	}
	do("a", install+`}`, 400)
	for _, name := range []string{"Workflow", "Provider", "WorkService", "ConnectorOps"} {
		rows, _ := g.Setup.Objects.List(context.Background(), name, "global")
		if len(rows) == 0 {
			t.Fatal(name)
		}
		for _, row := range rows {
			content := string(row.Content)
			if strings.Contains(content, "dummy-private") || strings.Contains(content, "example-key") {
				t.Fatal("credential persisted in object")
			}
			if name == "Workflow" && !strings.Contains(content, "enabled: false") {
				t.Fatal("workflow unexpectedly enabled")
			}
		}
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	for _, path := range files {
		b, _ := os.ReadFile(path)
		if strings.Contains(string(b), "dummy-private") || strings.Contains(string(b), "example-key") {
			t.Fatal("secret in plan")
		}
	}
}

func TestModelProfilesFollowConnectorAuth(t *testing.T) {
	repo := guideApply{&fakeObjects{rows: map[string][]*repository.Object{}}}
	repo.rows["ConnectorOps"] = []*repository.Object{{Kind: "ConnectorOps", Name: "connectops-agent-codex", Scope: "global", Content: []byte("spec: {mode: cli, ops: [codex-exec], config: {agentAuthScheme: bearer}}")}}
	var codex modelprovider.Profile
	for _, p := range ModelProfiles(context.Background(), repo) {
		if p.ID == "codex" {
			codex = p
		}
	}
	if codex.Auth != "bearer" || !codex.Installed {
		t.Fatalf("%+v", codex)
	}
}

func TestSetupDefaultAgent(t *testing.T) {
	ctx := context.Background()
	g := sampleOnboarding(t.TempDir())
	repo := g.Setup.Objects.(guideApply)
	repo.rows["ConnectorOps"] = []*repository.Object{{Kind: "ConnectorOps", Name: "connectops-agent-codex", Scope: "global", Content: []byte("spec: {mode: cli, ops: [codex-exec]}")}}
	choices, id := g.Setup.agentChoices(ctx)
	if id != "dsh" || len(choices) != 6 || choices[3].ID != "cursor" || !choices[1].Registered || choices[1].Bound {
		t.Fatalf("%s %+v", id, choices)
	}
	if err := g.Setup.saveDefaultAgent(ctx, choices[1], ProviderName); err != nil {
		t.Fatal(err)
	}
	_, id = g.Setup.agentChoices(ctx)
	if id != "codex" || g.Setup.DefaultAgentRef(ctx) != "Agent/global/setup-default" {
		t.Fatal(id)
	}
	raw := string(repo.rows["Agent"][0].Content)
	for _, field := range []string{"runtime: codex", "chatProvider: openai-default", "cliRef: ConnectorOps/global/connectops-agent-codex", "operation: codex-exec"} {
		if !strings.Contains(raw, field) {
			t.Fatal(raw)
		}
	}
	if _, err := g.onboard(ctx, "", onboardingRequest{Action: "initialize", Agent: "unknown"}); err == nil {
		t.Fatal("invalid agent accepted")
	}
}
func TestSetupGeminiModels(t *testing.T) {
	g := sampleOnboarding(t.TempDir())
	g.Setup.Client.Transport = guideTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://generativelanguage.googleapis.com/v1beta/models" || r.Header.Get("x-goog-api-key") != "demo-key" || r.Header.Get("Authorization") != "" {
			t.Fatal("wrong model request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"models":[{"name":"models/gemini-test","supportedGenerationMethods":["generateContent"]},{"name":"models/embed","supportedGenerationMethods":["embedContent"]}]}`))}, nil
	})
	res, err := g.Setup.models(context.Background(), ProviderCfg{BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", APIKey: "demo-key"})
	raw, _ := json.Marshal(res)
	if err != nil || string(raw) != `{"models":["gemini-test"]}` {
		t.Fatal(string(raw), err)
	}
}
