package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestWorkCapabilitiesResolvesPinnedProviders(t *testing.T) {
	f := workFixture{
		"Provider/global/host":  "{kind: machine, endpoint: 'ssh://ops@10.0.0.1:22', auth: {secret: {source: 'secret:ssh-key'}}, config: {host: 10.0.0.1, port: 22, passwordSecretRef: 'secret:pw', hostKeyFingerprint: 'SHA256:x'}}",
		"Provider/global/code":  "{connector: ConnectorOps/global/connectops-onedev, auth: {secret: {source: 'secret:git'}}, config: {baseUrl: 'https://git.example', owner: team, repositories: [a]}}",
		"Provider/global/model": "{connector: ConnectorOps/global/connectops-agent-dsh, auth: {secret: {source: 'secret:model'}}, config: {baseUrl: 'https://model.example/v1', defaultModel: 'm1', profile: headless}}",
	}
	versions := map[string]int64{"Provider/global/host": 1, "Provider/global/code": 1, "Provider/global/model": 1, "Agent/global/other": 1}
	caps := workCapabilities(context.Background(), f, versions)
	raw, _ := json.Marshal(caps)
	if strings.Contains(strings.ToLower(string(raw)), "secret") {
		t.Fatalf("credential source leaked into capabilities: %s", raw)
	}
	if len(caps) != 3 {
		t.Fatalf("want 3 providers, got %s", raw)
	}
	byRef := map[string]workCapability{}
	for _, c := range caps {
		byRef[c.Provider] = c
	}
	host := byRef["Provider/global/host"]
	if !slices.Contains(host.Roles, "machine") || host.Endpoint != "ssh://ops@10.0.0.1:22" || host.Config["host"] != "10.0.0.1" || host.Config["hostKeyFingerprint"] != "SHA256:x" {
		t.Fatalf("machine capability: %+v", host)
	}
	if _, leaked := host.Config["passwordSecretRef"]; leaked {
		t.Fatalf("secret config key kept: %+v", host.Config)
	}
	code := byRef["Provider/global/code"]
	if !slices.Contains(code.Roles, "http") || code.BaseURL != "https://git.example" || code.Config["owner"] != "team" || code.Connector == "" {
		t.Fatalf("http capability: %+v", code)
	}
	model := byRef["Provider/global/model"]
	if !slices.Contains(model.Roles, "model") || model.DefaultModel != "m1" || model.BaseURL != "https://model.example/v1" {
		t.Fatalf("model capability: %+v", model)
	}
	if caps := workCapabilities(context.Background(), nil, versions); len(caps) != 0 {
		t.Fatal("nil source returned capabilities")
	}
}
