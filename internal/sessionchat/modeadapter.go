package sessionchat

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"gopkg.in/yaml.v3"
)

const (
	ModeTalk    = "talk"
	ModeDirect  = "direct"
	ModeTask    = "task"
	ModeDocEdit = "doc-edit"

	CapabilityDocEdit         = "doc-edit"
	CapabilityTaskCreate      = "task-create"
	CapabilityCredentialInput = "credential-input"
)

type Mode struct {
	Name         string          `json:"name" yaml:"mode"`
	Enabled      bool            `json:"enabled" yaml:"enable"`
	Capabilities map[string]bool `json:"capabilities" yaml:"capabilities"`
	Level        string          `json:"level,omitempty" yaml:"-"`
	Route        string          `json:"-" yaml:"route"`
}

type ModeRoute struct {
	Scope string `json:"scope"`
	Fixed string `json:"fixed,omitempty"`
	Modes []Mode `json:"modes"`
}

// ModeAdapter resolves declarations from the live object store for each request.
type ModeAdapter struct {
	Objects     ObjectLister
	Definitions ObjectGetter
	ScopeOwner  func(scope string) string
}

func (a ModeAdapter) Resolve(ctx context.Context, scope string) (ModeRoute, error) {
	if scope == "" {
		scope = "global"
	}
	route := ModeRoute{Scope: scope, Modes: []Mode{
		{Name: ModeTalk, Enabled: true, Capabilities: map[string]bool{}},
		{Name: ModeDirect, Enabled: true, Capabilities: map[string]bool{CapabilityCredentialInput: true}},
		{Name: ModeTask, Enabled: true, Capabilities: map[string]bool{CapabilityTaskCreate: true}},
		{Name: ModeDocEdit, Enabled: true, Capabilities: map[string]bool{CapabilityDocEdit: true}},
	}}
	if a.Objects == nil {
		return route, nil
	}

	systemScope, _, _ := strings.Cut(scope, "/")
	scopes := []string{"global"}
	if systemScope != "global" {
		scopes = append(scopes, systemScope)
	}
	if scope != systemScope {
		scopes = append(scopes, scope)
	}
	installed := map[string]bool{}
	for _, key := range scopes {
		objects, err := a.Objects.List(ctx, "ChatMode", key)
		if errors.Is(err, repository.ErrNotRegistered) {
			return route, nil
		}
		if errors.Is(err, repository.ErrScope) && key != "global" {
			continue
		}
		if err != nil {
			return ModeRoute{}, fmt.Errorf("读取 %s 的对话模式: %w", key, err)
		}
		sort.SliceStable(objects, func(i, j int) bool { return objects[i].Name < objects[j].Name })
		fixed := ""
		applied := map[string]bool{}
		for _, object := range objects {
			var doc struct{ Spec Mode }
			if err := yaml.Unmarshal(object.Content, &doc); err != nil {
				return ModeRoute{}, fmt.Errorf("解析对话模式 %s/%s: %w", key, object.Name, err)
			}
			spec := doc.Spec
			for i, base := range route.Modes {
				if spec.Name != base.Name || applied[spec.Name] {
					continue
				}
				applied[spec.Name] = true
				installed[spec.Name] = true
				for capability, enabled := range spec.Capabilities {
					base.Capabilities[capability] = enabled
				}
				base.Enabled = spec.Enabled
				route.Modes[i] = base
				if route.Fixed == spec.Name {
					route.Fixed = ""
				}
				if fixed == "" && spec.Enabled && spec.Route == "fixed" {
					fixed = spec.Name
				}
			}
		}
		if fixed != "" {
			route.Fixed = fixed
		}
	}
	requirements, err := a.scopeModeRequirements(ctx, systemScope)
	if err != nil {
		return ModeRoute{}, err
	}
	if err := route.applyTemplateRequirements(requirements, installed); err != nil {
		return ModeRoute{}, err
	}
	return route, nil
}

func (s *Service) modeAdapter() ModeAdapter {
	return ModeAdapter{Objects: s.lister(), Definitions: s.Objects, ScopeOwner: s.ModeScopeOwner}
}

// ToolsFor reports the explicitly available capabilities for a mode.
func (r ModeRoute) ToolsFor(name string) []string {
	for _, mode := range r.Modes {
		if name != mode.Name || !mode.Enabled || (r.Fixed != "" && r.Fixed != name) {
			continue
		}
		var tools []string
		for name, enabled := range mode.Capabilities {
			if enabled {
				tools = append(tools, name)
			}
		}
		sort.Strings(tools)
		return tools
	}
	return nil
}

// Gate also handles entry points without a current mode, such as the host doc-edit bridge.
func (r ModeRoute) Gate(mode, capability string) bool {
	for _, item := range r.Modes {
		if mode != "" && item.Name != mode {
			continue
		}
		for _, tool := range r.ToolsFor(item.Name) {
			if tool == capability {
				return true
			}
		}
	}
	return false
}

// allowsDocumentSuggestion respects fixed routing while keeping this path text-only.
func (r ModeRoute) allowsDocumentSuggestion() bool {
	for _, mode := range r.Modes {
		if mode.Enabled && (mode.Name == ModeTalk || mode.Name == ModeDocEdit) &&
			(r.Fixed == "" || r.Fixed == mode.Name) {
			return true
		}
	}
	return false
}

func (r ModeRoute) prompt() string {
	var available []string
	for _, mode := range r.Modes {
		if mode.Enabled && (r.Fixed == "" || r.Fixed == mode.Name) {
			label := mode.Name
			if tools := r.ToolsFor(mode.Name); len(tools) > 0 {
				label += "（" + strings.Join(tools, "、") + "）"
			}
			available = append(available, label)
		}
	}
	if r.Fixed != "" {
		return "当前会话固定使用 " + strings.Join(available, "、") + " 模式。仅使用列出的能力。"
	}
	return "先按用户当前意图判断模式，可用模式：" + strings.Join(available, "、") + "。默认问答或澄清。仅使用所选模式声明的能力。"
}

// ResolveMode gives the stored session scope priority over a trusted host run scope.
func (s *Service) ResolveMode(ctx context.Context, id, hostScope string) (ModeRoute, error) {
	s.mu.Lock()
	sess := s.sessions()[id]
	scope := hostScope
	if sess != nil {
		scope = sess.Scope
	}
	s.mu.Unlock()
	return s.modeAdapter().Resolve(ctx, scope)
}
