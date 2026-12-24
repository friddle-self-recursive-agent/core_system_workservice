// Package modelprovider describes the installed model ConnectOps and their read-only probes.
package modelprovider

import (
	"embed"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Snapshots allow a source archive or a non-recursive clone to build offline.
//
//go:generate cp ../../connectors/providers/dsh/connector.yaml builtin/dsh.yaml
//go:generate cp ../../connectors/providers/deepseek/connector.yaml builtin/deepseek.yaml
//go:embed builtin/*.yaml
var builtins embed.FS

type Profile struct {
	Parameters []string `json:"parameters" yaml:"modelParameters"`
	ID         string   `json:"id" yaml:"modelProvider"`
	Title      string   `json:"title" yaml:"modelTitle"`
	Role       string   `json:"role" yaml:"modelRole"`
	BaseURL    string   `json:"baseUrl,omitempty" yaml:"defaultBaseUrl"`
	Connector  string   `json:"connector" yaml:"-"`
	Builtin    bool     `json:"builtin" yaml:"-"`
	Installed  bool     `json:"installed" yaml:"-"`
	Auth       string   `json:"auth" yaml:"agentAuthScheme"`
	Operation  string   `json:"operation,omitempty" yaml:"-"`
}

func Builtin(id string) ([]byte, bool) {
	if id != "dsh" && id != "deepseek" {
		return nil, false
	}
	b, err := builtins.ReadFile("builtin/" + id + ".yaml")
	return b, err == nil
}

var profiles = loadProfiles()

func Catalog() []Profile { return slices.Clone(profiles) }

func loadProfiles() []Profile {
	var out []Profile
	for _, id := range []string{"dsh", "deepseek"} {
		b, ok := Builtin(id)
		var o struct {
			Metadata struct{ Name string }
			Spec     struct{ Config Profile }
		}
		if !ok || yaml.Unmarshal(b, &o) != nil || o.Spec.Config.ID != id || o.Metadata.Name != "connectops-"+id {
			panic("invalid builtin model provider: " + id)
		}
		p := o.Spec.Config
		p.Connector = o.Metadata.Name
		p.Builtin, p.Installed = true, true
		out = append(out, p)
	}
	out = append(out,
		Profile{ID: "codex", Title: "Codex", Role: "agent", Connector: "connectops-agent-codex", Auth: "codex-auth-file", Operation: "codex-exec"},
		Profile{ID: "opencode", Title: "OpenCode", Role: "agent", Connector: "connectops-agent-opencode", Auth: "bearer", Operation: "opencode-exec"},
		Profile{ID: "glm", Title: "GLM", Role: "chat", Connector: "connectops-glm", Auth: "bearer"},
		Profile{ID: "cursor", Title: "Cursor", Role: "agent", Connector: "connectops-agent-cursor", Auth: "bearer", Operation: "cursor-exec"},
		Profile{ID: "magpie", Title: "Magpie", Role: "chat", Connector: "connectops-magpie", Auth: "bearer"},
	)
	for i := range out {
		if len(out[i].Parameters) == 0 {
			out[i].Parameters = []string{"defaultModel", "models", "modelTiers", "reasoningEffort"}
		}
	}
	return out
}

// Identify by explicit connector binding. Never infer an account from a model name.
func Find(name string) (Profile, bool) {
	name = strings.TrimPrefix(name, "ConnectorOps/global/")
	for _, p := range profiles {
		if p.ID == name || p.Connector == name || "connectops-"+p.ID == name {
			return p, true
		}
	}
	return Profile{}, false
}

func (p Profile) InstallCommand() string {
	return fmt.Sprintf("corectl model-bootstrap %s --execute", p.ID)
}
