package main

import (
	"encoding/json"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func TestCodexProxySharedProvider(t *testing.T) {
	const proxy = "Provider/global/shared-http"
	const endpoint = "http://127.0.0.1:17890"
	f := workFixture{
		"ConnectorOps/global/connectops-codex": "{mode: cli, ops: [codex-exec], config: {binary: /bin/false, chrootImage: worker}}",
		"Provider/global/model":                "{connector: ConnectorOps/global/connectops-codex, auth: {scheme: codex-auth-file, secret: {source: 'secret:model'}}}",
		proxy:                                  "{type: proxy, endpoint: 'http://127.0.0.1:17890', upstreamRef: Provider/global/shared}",
	}
	r := connectorAgentRuntime{repo: accountRepo{fixture: f}, ops: &opsRunBridge{secrets: fakeResolver{vals: map[string]string{"secret:model": "{}"}}}}
	for _, tc := range []struct {
		agent, extra string
		want         int
	}{{"Agent/global/a", "", 800000}, {"Agent/global/b", ", contextCompactTokens: 420000", 420000}} {
		agent := tc.agent
		f[agent] = "{defaultProvider: Provider/global/model, proxyProvider: " + proxy + tc.extra + "}"
		node := workflow.NodeView{AgentRef: agent, Connector: "connectops-codex", Unit: schemelib.NodeUnitAgent}
		_, _, raw, _, err := r.prepareRuntime(t.Context(), node, modelRoute{})
		var session schemelib.AgentSessionRuntime
		if err != nil || json.Unmarshal(raw, &session) != nil || session.Proxy != endpoint {
			t.Fatalf("%s proxy missing: %v", agent, err)
		}
		if session.ContextCompactTokens != tc.want {
			t.Fatalf("%s threshold = %d, want %d", agent, session.ContextCompactTokens, tc.want)
		}
	}
	for _, bad := range []string{"{type: proxy, enabled: false, endpoint: 'http://localhost:17890'}", "{type: machine}", "{type: proxy, kind: machine, endpoint: 'http://localhost:17890'}", "{type: proxy, endpoint: 'http://user:password@localhost:17890'}"} {
		f[proxy] = bad
		if _, err := r.proxy(t.Context(), proxy); err == nil {
			t.Fatal("invalid proxy accepted")
		}
	}
}
