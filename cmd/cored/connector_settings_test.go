package main

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func TestGeneratedConnectorSettings(t *testing.T) {
	for _, tt := range []struct {
		name, raw string
		want      map[string]any
	}{
		{"empty", "kind: ConnectorOps", nil},
		{"legacy", "config: {mode: cli}", map[string]any{"mode": "cli"}},
		{"spec", "spec: {config: {timeout: 10}}", map[string]any{"timeout": 10}},
		{"overlay", `config: {mode: cli, timeout: 45, writeEnabled: true, retries: 2, opaque: {v: 1}}
spec:
  config: {mode: http, writeEnabled: false, retries: 0}
  flow: custom
`, map[string]any{"mode": "http", "timeout": 45, "writeEnabled": false, "retries": 0, "opaque": map[string]any{"v": 1}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := connectorSettings([]byte(tt.raw))
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("settings=%v err=%v", got, err)
			}
		})
	}
	for _, raw := range []string{"config: broken", "spec: {config: [1]}", "spec: {config: {mode: cli, mode: http}}"} {
		if _, err := connectorSettings([]byte(raw)); err == nil {
			t.Errorf("accepted invalid configuration: %s", raw)
		}
	}
}

func TestGeneratedConnectorWireKeys(t *testing.T) {
	settings, err := connectorSettings([]byte(`spec:
  config:
    workspaceId: ws
    apiKeyRef: env:KEY
    dir: docs
    root: repo
    appIdRef: env:ID
    baseUrl: https://example.invalid
    healthPath: /ready
    tokenEnv: TEST_TOKEN
    sessionPaths: {summary: /summary}
    groupRoles: {dev: editor}
    clientSecretRef: env:CLIENT_SECRET
`))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	var aliyun schemelib.AliyunSystemOneConfig
	var docs schemelib.DocsConfig
	var gitfs schemelib.GitFSConfig
	var feishu schemelib.FeishuConfig
	var http schemelib.HTTPConfig
	var jev schemelib.JEVConfig
	var magpie schemelib.MagpieConfig
	var sso schemelib.AuthentikConfig
	for _, cfg := range []any{&aliyun, &docs, &gitfs, &feishu, &http, &jev, &magpie, &sso} {
		if err := json.Unmarshal(raw, cfg); err != nil {
			t.Fatal(err)
		}
	}
	if aliyun.WorkspaceID != "ws" || aliyun.APIKeyRef != "env:KEY" || docs.Dir != "docs" || gitfs.Root != "repo" ||
		feishu.AppIDRef != "env:ID" || http.HealthPath != "/ready" || jev.TokenEnv != "TEST_TOKEN" || magpie.SessionPaths["summary"] != "/summary" ||
		sso.GroupRoles["dev"] != "editor" || sso.ClientSecretRef != "env:CLIENT_SECRET" {
		t.Fatal("connector keys drifted from the wire format")
	}
	if http.BaseURL != "https://example.invalid" || feishu.BaseURL != http.BaseURL || jev.BaseURL != http.BaseURL || magpie.BaseURL != http.BaseURL {
		t.Fatal("inconsistent baseUrl")
	}
}

func TestGeneratedConnectorBinding(t *testing.T) {
	raw := []byte(`config:
  binary: legacy
  baseURL: https://gateway.invalid
  tokenRef: env:LEGACY
  chrootImage: base
  env: {A: "env:FIRST", B: "env:OLD"}
spec:
  provider: model
  remote: {provider: worker}
  config:
    binary: "  agent  "
    baseUrl: https://wrong.invalid
    chrootImage: " "
    tokenRef: 42
    env: {B: "env:SECOND"}
    agentAuthScheme: session
    terminalOp: reconnect
    verificationOperation: attest
    requiredChecks: unit
`)
	cfg, err := parseConnectorAuthConfig(&repository.Object{Scope: "global", Name: "example", ResourceVersion: 7, Content: raw})
	if err != nil {
		t.Fatal(err)
	}
	s := cfg.settings
	if cfg.cli == nil || cfg.cli.Binary != "agent" || s.BaseURL != "https://gateway.invalid" || s.TokenRef != "env:LEGACY" || s.ChrootImage != "base" ||
		s.AgentAuthScheme != "session" || s.TerminalOp != "reconnect" || s.VerificationOperation != "attest" || s.RequiredChecks != "unit" ||
		cfg.Spec.Provider != "model" || cfg.Spec.Remote.Provider != "worker" || cfg.revision != 7 ||
		!reflect.DeepEqual(s.Env, map[string]any{"A": "env:FIRST", "B": "env:SECOND"}) {
		t.Fatal("connector fallback, environment merge or routing changed")
	}
}
