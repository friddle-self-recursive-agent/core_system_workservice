package setup

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/modelprovider"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// Match the execution backends in cmd/connectops-agent. Do not turn an
// arbitrary ConnectorOps (or a model suggestion) into a default executor.
type setupAgent struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Connector  string `json:"connector,omitempty"`
	Operation  string `json:"operation,omitempty"`
	Registered bool   `json:"registered"`
	Bound      bool   `json:"bound"`
	provider   string
}

const defaultAgentName = "setup-default"
const defaultAgentRef = schemelib.KindAgent + "/global/" + defaultAgentName

func (s *Service) agentChoices(ctx context.Context) ([]setupAgent, string) {
	choices := []setupAgent{{ID: "dsh", Title: "DSH", Registered: true, Bound: true}}
	for _, p := range modelprovider.Catalog() {
		if p.Operation != "" {
			choices = append(choices, setupAgent{ID: p.ID, Title: p.Title, Connector: p.Connector, Operation: p.Operation})
		}
	}
	// Preserve compatibility with existing Claude and Pi installations.
	choices = append(choices, setupAgent{ID: "claude", Title: "Claude Code", Connector: "connectops-agent-claude-code", Operation: "claude-exec"}, setupAgent{ID: "pi", Title: "Pi", Connector: "connectops-agent-pi", Operation: "pi-exec"})
	current := "dsh"
	if s.Objects == nil {
		return choices, current
	}
	var agent struct{ Spec struct{ Runtime string } }
	if obj, err := s.Objects.Get(ctx, schemelib.KindAgent, "global", defaultAgentName); err == nil && obj != nil && yaml.Unmarshal(obj.Content, &agent) == nil {
		for _, c := range choices {
			if c.ID == agent.Spec.Runtime {
				current = c.ID
			}
		}
	}
	providers, err := s.Objects.List(ctx, schemelib.KindProvider, "global")
	if err != nil {
		return choices, current
	}
	for i := 1; i < len(choices); i++ {
		c := &choices[i]
		obj, err := s.Objects.Get(ctx, schemelib.KindConnectorOps, "global", c.Connector)
		var doc struct {
			Spec struct {
				Mode   string
				Ops    []string
				Config struct {
					Auth string `yaml:"agentAuthScheme"`
				}
			}
		}
		if err != nil || obj == nil || yaml.Unmarshal(obj.Content, &doc) != nil || !slices.Contains(doc.Spec.Ops, c.Operation) || !(doc.Spec.Mode == schemelib.ConnectorOpsSpecModeCli || doc.Spec.Mode == schemelib.ConnectorOpsSpecModeBoth) {
			continue
		}
		c.Registered = true
		scheme := doc.Spec.Config.Auth
		if scheme == "" {
			scheme = "codex-auth-file"
		}
		for _, p := range providers {
			var provider struct {
				Spec struct {
					Connector string
					Auth      struct {
						Scheme string
						Secret struct{ Source string }
					}
				}
			}
			if p == nil || yaml.Unmarshal(p.Content, &provider) != nil || strings.TrimPrefix(provider.Spec.Connector, schemelib.KindConnectorOps+"/global/") != c.Connector || provider.Spec.Auth.Scheme != scheme || !strings.HasPrefix(provider.Spec.Auth.Secret.Source, "secret:") {
				continue
			}
			if c.provider != "" {
				c.provider = ""
				c.Bound = false
				break
			}
			c.provider = p.Name
			c.Bound = true
		}
	}
	return choices, current
}

// Only sessions without an explicit agent or scheme use the onboarding default.
// Keep an explicit CLI startup binding separate from the HTTP chat provider.
func (s *Service) DefaultAgentRef(ctx context.Context) string {
	if s.Objects != nil {
		obj, err := s.Objects.Get(ctx, schemelib.KindAgent, "global", defaultAgentName)
		if err == nil && obj != nil {
			var d struct {
				Metadata struct{ Labels map[string]string }
			}
			if yaml.Unmarshal(obj.Content, &d) == nil && d.Metadata.Labels["managed-by"] == "setup" {
				return defaultAgentRef
			}
		}
	}
	return ""
}
func (s *Service) saveDefaultAgent(ctx context.Context, c setupAgent, chat string) error {
	if s.Applier == nil || s.Objects == nil {
		return errors.New("默认 Agent 需要对象写权限")
	}
	var rv int64
	agents, err := s.Objects.List(ctx, schemelib.KindAgent, "global")
	if err != nil {
		return errors.New("无法读取 Agent")
	}
	for _, obj := range agents {
		if obj != nil && obj.Name == defaultAgentName {
			if s.DefaultAgentRef(ctx) == "" {
				return errors.New("默认 Agent 名称与已有对象冲突，已保留原对象")
			}
			rv = obj.ResourceVersion
		}
	}
	spec := schemelib.AgentSpec{Runtime: c.ID, DefaultProvider: chat, ChatProvider: chat}
	if c.Connector != "" {
		// An unbound CLI uses a dedicated provider reference. It must never
		// receive the HTTP provider's API key in place of its own credentials.
		cli := c.provider
		if cli == "" {
			cli = c.Connector
		}
		spec.DefaultProvider = schemelib.KindProvider + "/global/" + cli
		spec.Startup = map[string]any{"cliRef": schemelib.KindConnectorOps + "/global/" + c.Connector, "operation": c.Operation}
	}
	content, err := yaml.Marshal(map[string]any{schemelib.EnvelopeFieldApiVersion: "core/v1", schemelib.EnvelopeFieldKind: schemelib.KindAgent, schemelib.EnvelopeFieldMetadata: map[string]any{"scope": "global", "name": defaultAgentName, "labels": map[string]string{"managed-by": "setup"}}, schemelib.EnvelopeFieldSpec: spec})
	if err != nil {
		return err
	}
	_, err = s.Applier.Apply(ctx, &repository.Object{Kind: schemelib.KindAgent, Scope: "global", Name: defaultAgentName, ResourceVersion: rv, Content: content}, apply.Options{FieldManager: "setup", ReasonRef: "setup/default-agent"})
	if err != nil {
		return errors.New("默认 Agent 保存失败，请检查 Agent 声明和全局写权限")
	}
	return nil
}
