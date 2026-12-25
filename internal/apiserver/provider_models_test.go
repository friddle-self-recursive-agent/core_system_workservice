package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/modelprovider"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

func TestModelDiscoveryAuthorizationAndRevision(t *testing.T) {
	repo := probeObjects{&providerMemory{rows: map[string]*repository.Object{}}}
	add := func(k, n, s string) {
		repo.rows[n] = &repository.Object{Kind: k, Scope: "global", Name: n, ResourceVersion: 5, Content: []byte("spec: " + s)}
	}
	add("Provider", "account", "{kind: llm, connector: ConnectorOps/global/connectops-agent-codex, auth: {scheme: codex-auth-file, secret: {source: 'secret:fixture'}}, config: {defaultModel: demo, models: [demo, old], modelTiers: {high: high}, baseUrl: 'https://hidden.invalid/v1'}}")
	add("ConnectorOps", "connectops-agent-codex", "{mode: cli, ops: [codex-exec,codex-models], config: {modelProvider: codex, modelProtocol: agent-models-v1, agentAuthScheme: codex-auth-file}}")
	calls := 0
	health := &providerhealth.Registry{}
	if err := health.Record("Provider/global/account", 5, "quota-exhausted"); err != nil {
		t.Fatal(err)
	}
	d := &deps{objects: repo, applier: repo, o: &options{perm: permission.NewLoadedSystem(), health: health, modelListCLI: func(ctx context.Context, p, c *repository.Object, id string) modelprovider.Discovery {
		if id != "codex" || p.Name != "account" || c.Name != "connectops-agent-codex" {
			t.Fatal("wrong binding")
		}
		calls++
		if calls == 2 {
			updated := *c
			updated.ResourceVersion++
			repo.rows[c.Name] = &updated
		}
		return modelprovider.Discovery{Models: []string{"fresh"}, Reason: "catalogue-ready", Quota: "unknown"}
	}}}
	mux := http.NewServeMux()
	registerProviderHealth(d, mux)
	request := func(method, body string, authenticated bool, expected int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/v1/provider-health/global/account", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set(SubjectHeader, `{"user":"admin","roles":["global/admin"]}`)
		if authenticated {
			r = withSubjectSource(r, SubjectSourceSession)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != expected || strings.Contains(w.Body.String(), "secret:") || strings.Contains(w.Body.String(), "hidden.invalid") {
			t.Fatalf("HTTP %d %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	const action = `{"action":"models","revision":5}`
	if b := request("GET", "", true, 200); !strings.Contains(b, `"configured":["demo","old","high"]`) {
		t.Fatal(b)
	}
	request("POST", action, false, 401)
	request("POST", `{"action":"models","revision":5,"endpoint":"override"}`, true, 400)
	request("POST", `{"action":"models","revision":4}`, true, 409)
	request("POST", `{"action":"models","revision":5,"agent":"Agent/global/a"}`, true, 400)
	if calls != 0 {
		t.Fatal("unsolicited discovery")
	}
	var resp providerStatus
	if json.Unmarshal([]byte(request("POST", action, true, 200)), &resp) != nil || resp.Models == nil || resp.Models.Discovery == nil || resp.Models.Discovery.Models[0] != "fresh" || resp.Observation.Reason != "quota-exhausted" {
		t.Fatal(resp)
	}
	request("POST", action, true, 409)
	delete(repo.rows, "connectops-agent-codex")
	if b := request("POST", action, true, 200); !strings.Contains(b, "missing-binding") || !strings.Contains(b, "model-bootstrap codex") {
		t.Fatal(b)
	}
	if calls != 2 || health.Read("Provider/global/account", 5).Reason != "quota-exhausted" {
		t.Fatal("failed discovery changed health")
	}
}

func TestModelProfileBinding(t *testing.T) {
	repo := probeObjects{&providerMemory{rows: map[string]*repository.Object{}}}
	d := &deps{objects: repo, o: &options{}}
	for _, p := range modelprovider.Catalog() {
		op := "model-list"
		protocol := "openai-models-v1"
		if p.Operation != "" {
			op = p.ID + "-models"
			protocol = "agent-models-v1"
		}
		if !p.Builtin {
			repo.rows[p.Connector] = &repository.Object{Kind: "ConnectorOps", Name: p.Connector, Scope: "global", Content: []byte("spec: {mode: cli, ops: [" + op + "], config: {modelProtocol: " + protocol + ", modelProvider: " + p.ID + "}}")}
		}
		provider := &repository.Object{Kind: "Provider", Scope: "global", Name: "fixture", Content: []byte("spec: {kind: llm, connector: " + p.Connector + ", config: {baseUrl: 'https://example.invalid/v1'}, auth: {scheme: " + p.Auth + ", secret: {source: 'secret:ref'}}}")}
		m := d.modelOptions(t.Context(), provider)
		if m == nil || m.Profile != p.ID || m.State != "available" {
			t.Fatalf("%s %+v", p.ID, m)
		}
	}
}

// Codex speaks to an API key only when its connector declares that scheme.
func TestCodexAPIKeyBinding(t *testing.T) {
	repo := probeObjects{&providerMemory{rows: map[string]*repository.Object{}}}
	add := func(k, n, s string) {
		repo.rows[n] = &repository.Object{Kind: k, Scope: "global", Name: n, ResourceVersion: 5, Content: []byte("spec: " + s)}
	}
	const connector = "{mode: cli, ops: [codex-exec,codex-models], config: {modelProvider: codex, modelProtocol: agent-models-v1, agentAuthScheme: "
	account := func(scheme, config string) string {
		return "{kind: llm, connector: ConnectorOps/global/connectops-agent-codex, auth: {scheme: " + scheme + ", secret: {source: 'secret:fixture'}}, config: {defaultModel: demo" + config + "}}"
	}
	d := &deps{objects: repo, o: &options{}}
	for _, tc := range []struct{ connector, provider, state, auth string }{
		{"bearer", "bearer", "available", "bearer"},
		{"codex-auth-file", "bearer", "missing-binding", ""},
		{"bearer", "codex-auth-file", "missing-binding", ""},
	} {
		add("Provider", "account", account(tc.provider, ", baseUrl: 'https://example.invalid/v1'"))
		add("ConnectorOps", "connectops-agent-codex", connector+tc.connector+"}}")
		m := d.modelOptions(t.Context(), repo.rows["account"])
		if m == nil || m.Profile != "codex" || m.State != tc.state || m.Auth != tc.auth {
			t.Fatalf("%s: %+v", tc.state, m)
		}
	}
	add("Provider", "account", account("bearer", ""))
	if m := d.modelOptions(t.Context(), repo.rows["account"]); m == nil || m.State != "invalid-endpoint" {
		t.Fatal("an API key without a model endpoint was accepted")
	}
}
