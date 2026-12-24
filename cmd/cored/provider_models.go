package main

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/modelprovider"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"gopkg.in/yaml.v3"
)

// Send just the selected account's auth to a registered, read-only operation.
// Do not prepare a task, attach checkout files or start a model session.
func (r *connectorAgentRuntime) listModels(ctx context.Context, provider, connector *repository.Object, id string) modelprovider.Discovery {
	if provider == nil || connector == nil || provider.Scope != "global" || connector.Scope != "global" || (id != "opencode" && id != "codex" && id != "cursor") {
		return modelprovider.Result("missing-binding")
	}
	cfg, err := parseConnectorAuthConfig(connector)
	var p agentCLIProvider
	if err != nil || r.ops == nil || r.ops.secrets == nil || cfg.cli == nil || cfg.value("chrootImage") == "" || cfg.value("modelProtocol") != "agent-models-v1" || cfg.value("modelProvider") != id ||
		yaml.Unmarshal(provider.Content, &p) != nil || strings.TrimPrefix(p.Spec.Connector, "ConnectorOps/global/") != connector.Name ||
		p.Spec.Auth.Scheme != cfg.value("agentAuthScheme") || !strings.HasPrefix(p.Spec.Auth.Secret.Source, "secret:") {
		return modelprovider.Result("missing-binding")
	}
	key, err := r.ops.secrets.Resolve(p.Spec.Auth.Secret.Source)
	if err != nil || strings.TrimSpace(key) == "" {
		return modelprovider.Result("missing-credential")
	}
	auth, err := agentRuntimeAuth(p.Spec.Auth.Scheme, "", key)
	if err != nil {
		return modelprovider.Result("missing-credential")
	}
	envelope, err := json.Marshal(map[string]any{"image": cfg.value("chrootImage"), "auth": auth})
	if err != nil {
		return modelprovider.Result("missing-credential")
	}
	raw, err := invokeConnectorRuntime(ctx, r.repo, r.ops.secrets, cfg, id+"-models", nil, envelope)
	if ctx.Err() != nil {
		return modelprovider.Result("model-timeout")
	}
	if err != nil {
		return modelprovider.Result("call-failed")
	}
	var response struct{ Models []string }
	if len(raw) > 1<<20 || json.Unmarshal(raw, &response) != nil {
		return modelprovider.Result("model-invalid-response")
	}
	d := modelprovider.Result("catalogue-ready")
	for _, m := range modelprovider.Choices(response.Models, key) {
		if !strings.Contains(key, m) {
			d.Models = append(d.Models, m)
		}
	}
	if len(d.Models) == 0 {
		return modelprovider.Result("no-models")
	}
	return d
}
