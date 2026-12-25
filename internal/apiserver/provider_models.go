package apiserver

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/magpie"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/modelprovider"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// CLI discovery receives only the two versioned objects selected on the server.
type ModelListCLI func(context.Context, *repository.Object, *repository.Object, string) modelprovider.Discovery

func WithModelListCLI(fn ModelListCLI) Option { return func(o *options) { o.modelListCLI = fn } }

type modelOptions struct {
	Profile    string                   `json:"profile"`
	Auth       string                   `json:"auth,omitempty"`
	Configured []string                 `json:"configured"`
	Parameters []string                 `json:"parameters"`
	Install    string                   `json:"install,omitempty"`
	State      string                   `json:"state"`
	Discovery  *modelprovider.Discovery `json:"discovery,omitempty"`
	conn       *repository.Object
	ref, base  string
}

func declaredModels(config map[string]any) []string {
	def, _ := config["defaultModel"].(string)
	ids := []string{def}
	if models, ok := config["models"].([]any); ok {
		for _, x := range models {
			if m, ok := x.(string); ok {
				ids = append(ids, m)
			}
		}
	}
	for _, k := range []string{"modelTiers", "models"} {
		tiers, _ := config[k].(map[string]any)
		for _, tier := range []string{"low", "standard", "high"} {
			if m, ok := tiers[tier].(string); ok {
				ids = append(ids, m)
			}
		}
	}
	return modelprovider.Choices(ids, "")
}

// Keep the catalogue and discovery API on the same connector registry.
// Listing capabilities must not probe a connector or access credentials.
func providerModelBinding(spec map[string]any) (string, modelprovider.Profile, bool, bool) {
	kind, err := scheme.ProviderSubtypeOf(spec)
	key, _ := spec[schemelib.ProviderFieldConnector].(string)
	key = strings.TrimPrefix(key, "ConnectorOps/global/")
	profile, known := modelprovider.Find(key)
	ok := err == nil && !strings.Contains(key, "/") && (kind == "llm" || kind == "openai" ||
		known && (kind == "" || kind == "cli" || kind == "generic"))
	return key, profile, known, ok
}

func (d *deps) modelOptions(ctx context.Context, p *repository.Object) *modelOptions {
	if p.Scope != "global" {
		return nil
	}
	spec := scheme.SpecOfYAMLDoc(p.Content)
	key, profile, known, ok := providerModelBinding(spec)
	if !ok {
		return nil
	}
	cfg, _ := spec[schemelib.ProviderFieldConfig].(map[string]any)
	auth, _ := spec[schemelib.ProviderFieldAuth].(map[string]any)
	secret, _ := auth["secret"].(map[string]any)
	m := &modelOptions{Configured: declaredModels(cfg), Parameters: []string{"defaultModel", "models", "modelTiers", "reasoningEffort"}, Profile: "openai", State: "available"}
	m.ref, _ = secret["source"].(string)
	m.base, _ = cfg["baseUrl"].(string)
	mode, _ := auth["scheme"].(string)
	if mode == "" {
		mode = "bearer"
	}
	if spec[schemelib.ProviderFieldEnabled] == false {
		m.State = "disabled"
		return m
	}
	if known {
		m.Profile = profile.ID
		m.Parameters = profile.Parameters
	}
	if key != "" {
		obj, err := d.objects.Get(ctx, schemelib.KindConnectorOps, "global", key)
		if err != nil || obj == nil {
			if !profile.Builtin {
				m.State = "missing-binding"
				if known {
					m.Install = profile.InstallCommand()
				}
				return m
			}
		} else {
			m.conn = obj
			cs := scheme.SpecOfYAMLDoc(obj.Content)
			if cs[schemelib.ConnectorOpsFieldEnabled] == false {
				m.State = "disabled"
				return m
			}
			cc, _ := cs[schemelib.ConnectorOpsFieldConfig].(map[string]any)
			if !known {
				id, _ := cc["modelProvider"].(string)
				profile, known = modelprovider.Find(id)
				if !known {
					m.State = "unsupported"
					return m
				}
				m.Profile = profile.ID
				m.Parameters = profile.Parameters
			}
			if declared, _ := cc["modelProvider"].(string); declared != "" && declared != profile.ID {
				m.State = "missing-binding"
				return m
			}
			if expected, _ := cc["agentAuthScheme"].(string); expected != "" && mode != expected {
				m.State = "missing-binding"
				return m
			}
			if profile.Operation != "" && (mode != "bearer" || profile.ID == "cursor" || profile.ID == "codex") {
				ops, _ := cs[schemelib.ConnectorOpsFieldOps].([]any)
				if cc["modelProtocol"] != "agent-models-v1" || !slices.Contains(ops, any(profile.ID+"-models")) || (cs[schemelib.ConnectorOpsFieldMode] != "cli" && cs[schemelib.ConnectorOpsFieldMode] != "both") {
					m.State = "unsupported"
					return m
				}
			}
		}
	}
	if !strings.HasPrefix(m.ref, "secret:") || len(m.ref) <= len("secret:") {
		m.State = "missing-credential"
		return m
	}
	switch mode {
	case "bearer":
		if m.Profile == "codex" {
			m.State = "missing-binding"
			return m
		}
		if m.Profile != "cursor" && m.base == "" {
			m.State = "invalid-endpoint"
			return m
		}
	case "codex-auth-file", "opencode-auth-file":
		if mode != m.Profile+"-auth-file" || m.conn == nil {
			m.State = "missing-binding"
			return m
		}
	default:
		m.State = "unsupported"
		return m
	}
	m.Auth = mode
	return m
}

func (d *deps) discoverModels(ctx context.Context, p *repository.Object, m *modelOptions) modelprovider.Discovery {
	if m.State != "available" {
		return modelprovider.Result(m.State)
	}
	if m.Auth != "bearer" || m.Profile == "cursor" {
		if d.o.modelListCLI == nil || m.conn == nil {
			return modelprovider.Result("unsupported")
		}
		return d.o.modelListCLI(ctx, p, m.conn, m.Profile)
	}
	store, _ := d.o.secrets.(connectors.SecretStore)
	key, err := connectors.ResolveSecret(m.ref, store, nil)
	if err != nil || strings.TrimSpace(key) == "" {
		return modelprovider.Result("missing-credential")
	}
	if m.Profile == "magpie" {
		return magpie.DiscoverModels(ctx, nil, m.base, key)
	}
	return modelprovider.Discover(ctx, nil, m.base, key)
}

func (d *deps) serveModelList(w http.ResponseWriter, ctx context.Context, p *repository.Object, out providerStatus) {
	if out.Models == nil {
		writeJSON(w, 422, map[string]string{"error": "此 Provider 不支持模型发现"})
		return
	}
	probe, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	result := d.discoverModels(probe, p, out.Models)
	// Never label a successful catalogue request as an inference success or erase a previous failure.
	for _, obj := range []*repository.Object{p, out.Models.conn} {
		if obj == nil {
			continue
		}
		cur, err := d.objects.Get(ctx, obj.Kind, obj.Scope, obj.Name)
		if err != nil || cur == nil || cur.ResourceVersion != obj.ResourceVersion {
			writeJSON(w, 409, map[string]string{"error": "探测期间绑定已变更，请刷新"})
			return
		}
	}
	out.Models.Discovery = &result
	writeJSON(w, 200, out)
}

func (d *deps) modelProfiles(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	l := &systemLifecycle{deps: d}
	if !l.admin(r) {
		writeJSON(w, 403, map[string]string{"error": "需要管理员权限"})
		return
	}
	ctx := repository.WithDocumentAccess(r.Context(), subjectFrom(r, nil).ID(), func(scope, action string) bool { return scope == "global" && action == "read" })
	writeJSON(w, 200, map[string]any{"profiles": setup.ModelProfiles(ctx, d.objects), "modelPool": "provider-health-v1"})
}
