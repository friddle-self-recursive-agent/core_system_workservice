package sessionchat

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

const (
	// Canonical chat modes. Modes are UI/behaviour presets in the unified
	// agent chat; tool access is never restricted by mode.
	ModeChat              = "chat"
	ModeChatEdit          = "chat-edit"
	ModeChatInstallSystem = "chat-install-system"
	ModeChatSystemControl = "chat-system-control"

	// Legacy mode names accepted in stored objects, ChatSchemes and transcripts.
	ModeTalk    = ModeChat
	ModeDocEdit = ModeChatEdit
	ModeInstall = ModeChatInstallSystem
	ModeDebug   = ModeChatSystemControl
	ModeTask    = "task"
	ModeDirect  = "direct"

	CapabilityDocEdit         = "doc-edit"
	CapabilityTaskCreate      = "task-create"
	CapabilityCredentialInput = "credential-input"

	ToolWorkflowAuthoring = "workflow-authoring"
	ToolContextFind       = "context.find"
	ToolTaskSubmit        = "task.submit"
	ToolDocumentEdit      = "document.edit"
	ToolCredentialInput   = "credential.input"
	ToolSandboxExec       = "sandbox.exec"
	ToolFileRead          = "file.read"
	ToolFileWrite         = "file.write"
	ToolWebFetch          = "web.fetch"
	ToolWebSearch         = "web.search"
	ToolWorkflowRun       = "workflow.run"
	ToolPresentCard       = "present_card"

	SimpleTaskWorkflow = "Workflow/global/simple-task"
	BugReportWorkflow  = "Workflow/global/cored-bug-report"
)

type Mode struct {
	Template     workcontext.Template `json:"-" yaml:"-"`
	Name         string               `json:"name" yaml:"mode"`
	Title        string               `json:"title,omitempty" yaml:"title"`
	Enabled      bool                 `json:"enabled" yaml:"enable"`
	Capabilities map[string]bool      `json:"capabilities" yaml:"capabilities"`
	Level        string               `json:"level,omitempty" yaml:"-"`
	Route        string               `json:"-" yaml:"route"`
	Ref          string               `json:"ref,omitempty" yaml:"-"`
	DesignRef    string               `json:"designRef" yaml:"designRef"`
	RefRules     []string             `json:"refRules" yaml:"refRules"`
	RefDocs      []string             `json:"refDocs" yaml:"refDocs"`
	Workflows    []string             `json:"workflows" yaml:"workflows"`
	Tools        []string             `json:"tools" yaml:"tools"`
	Prompt       string               `json:"prompt" yaml:"prompt"`
}

type ModeRoute struct {
	Scope string `json:"scope"`
	Fixed string `json:"fixed,omitempty"`
	Modes []Mode `json:"modes"`
}

type ModeDecision struct {
	Mode       string   `json:"mode,omitempty"`
	Source     string   `json:"source"`
	Model      string   `json:"model,omitempty"`
	Confidence *float64 `json:"confidence,omitempty"`
}

// canonicalMode maps legacy mode declarations to the unified chat presets.
func canonicalMode(name string) string {
	switch strings.TrimSpace(name) {
	case ModeChat, "talk", "direct", "task":
		return ModeChat
	case ModeChatEdit, "doc-edit":
		return ModeChatEdit
	case ModeChatInstallSystem, "install":
		return ModeChatInstallSystem
	case ModeChatSystemControl, "debug":
		return ModeChatSystemControl
	}
	return ""
}

func modePriority(name string) []string {
	switch name {
	case ModeChat:
		return []string{ModeChat, "talk", "direct", "task"}
	case ModeChatEdit:
		return []string{ModeChatEdit, "doc-edit"}
	case ModeChatInstallSystem:
		return []string{ModeChatInstallSystem, "install"}
	case ModeChatSystemControl:
		return []string{ModeChatSystemControl, "debug"}
	}
	return []string{name}
}

// canonicalModeList normalises a ChatScheme/ChatModeScheme mode list. The old
// full default set (talk/direct/task/doc-edit) maps to all four UI presets so
// existing instances expose install and system-control without a migration.
func canonicalModeList(names []string) []string {
	legacyFull := false
	explicitNew := false
	var out []string
	add := func(name string) {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	for _, raw := range names {
		raw = strings.TrimSpace(raw)
		if raw == ModeChat || raw == ModeChatEdit || raw == ModeChatInstallSystem || raw == ModeChatSystemControl {
			explicitNew = true
		}
		if raw == "task" || raw == "direct" {
			legacyFull = true
		}
		if c := canonicalMode(raw); c != "" {
			add(c)
		}
	}
	if legacyFull && !explicitNew {
		for _, c := range []string{ModeChat, ModeChatEdit, ModeChatInstallSystem, ModeChatSystemControl} {
			add(c)
		}
	}
	return out
}

func (s *Service) routeMessage(ctx context.Context, route ModeRoute, text string) (ModeRoute, *ModeDecision) {
	if route.Fixed != "" {
		return route, &ModeDecision{Mode: route.Fixed, Source: "fixed"}
	}
	// Normal chat is the unified agent; presets are chosen by the user through
	// mode-switch cards. Only fall back to the rule judge when chat is disabled.
	if _, ok := route.Active(ModeChat); ok {
		return route, &ModeDecision{Mode: ModeChat, Source: "chat"}
	}
	if s.JudgeMode == nil {
		for _, mode := range route.Modes {
			if mode.Enabled {
				return route, &ModeDecision{Mode: mode.Name, Source: "fallback"}
			}
		}
		return route, nil
	}
	var enabled []string
	for _, mode := range route.Modes {
		if mode.Enabled {
			enabled = append(enabled, mode.Name)
		}
	}
	if len(enabled) == 1 {
		route.Fixed = enabled[0]
		return route, &ModeDecision{Mode: route.Fixed, Source: "fixed"}
	}
	if len(enabled) == 0 {
		return route, nil
	}
	decision, err := s.JudgeMode(ctx, enabled, text)
	if err == nil {
		if mode := canonicalMode(decision.Mode); mode != "" && slices.Contains(enabled, mode) {
			decision.Mode = mode
			route.Fixed = mode
			return route, &decision
		}
	}
	return route, &ModeDecision{Source: "fallback"}
}

// ModeAdapter resolves declarations from the live object store for each request.
type ModeAdapter struct {
	Objects     ObjectLister
	Definitions ObjectGetter
	ScopeOwner  func(scope string) string
}

type modeSpec struct {
	raw    string
	object string
	spec   Mode
}

// mergeModeSpecs folds legacy declarations into one canonical preset. A native
// declaration always wins field-wise; legacy ones contribute their enabled
// state, capabilities, workflows and tools.
func mergeModeSpecs(name string, specs []modeSpec) Mode {
	primary := -1
	for _, want := range modePriority(name) {
		for i, item := range specs {
			if item.raw == want {
				primary = i
				break
			}
		}
		if primary >= 0 {
			break
		}
	}
	if primary < 0 && len(specs) > 0 {
		primary = 0
	}
	out := Mode{Name: name, Capabilities: map[string]bool{}, Workflows: []string{}}
	if primary >= 0 {
		p := specs[primary].spec
		out = p
		out.Name = name
		if out.Capabilities == nil {
			out.Capabilities = map[string]bool{}
		}
		if specs[primary].raw != name && specs[primary].object == "chat-mode-"+specs[primary].raw {
			// Legacy builtin per-mode restrictions (talk had doc-edit:false etc.)
			// must not disable capabilities now unified into one canonical mode.
			cleaned := map[string]bool{}
			for k, v := range out.Capabilities {
				if v {
					cleaned[k] = true
				}
			}
			out.Capabilities = cleaned
		}
		if out.Workflows == nil {
			out.Workflows = []string{}
		}
	}
	enabled := false
	for _, item := range specs {
		s := item.spec
		if s.Enabled {
			enabled = true
		}
		for k, v := range s.Capabilities {
			if v {
				out.Capabilities[k] = true
			}
		}
		for _, list := range [][]string{s.Workflows, s.Tools} {
			for _, v := range list {
				if v != "" && !slices.Contains(outWorkflowsOrTools(out, s), v) {
					if slices.Contains(s.Workflows, v) {
						if !slices.Contains(out.Workflows, v) {
							out.Workflows = append(out.Workflows, v)
						}
					} else if !slices.Contains(out.Tools, v) {
						out.Tools = append(out.Tools, v)
					}
				}
			}
		}
	}
	out.Enabled = enabled
	return out
}

func outWorkflowsOrTools(out Mode, s Mode) []string {
	return append(append([]string{}, out.Workflows...), out.Tools...)
}

func (a ModeAdapter) Resolve(ctx context.Context, scope string) (ModeRoute, error) {
	if scope == "" {
		scope = "global"
	}
	route := ModeRoute{Scope: scope, Modes: defaultModes()}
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
		objects, err := a.Objects.List(ctx, schemelib.KindChatMode, key)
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
		groups := map[string][]modeSpec{}
		var order []string
		for _, object := range objects {
			var doc struct{ Spec Mode }
			if err := yaml.Unmarshal(object.Content, &doc); err != nil {
				return ModeRoute{}, fmt.Errorf("解析对话模式 %s/%s: %w", key, object.Name, err)
			}
			name := canonicalMode(doc.Spec.Name)
			if name == "" {
				continue
			}
			if _, ok := groups[name]; !ok {
				order = append(order, name)
			}
			doc.Spec.Ref = "ChatMode/" + key + "/" + object.Name
			groups[name] = append(groups[name], modeSpec{raw: doc.Spec.Name, object: object.Name, spec: doc.Spec})
		}
		fixed := ""
		for _, name := range order {
			merged := mergeModeSpecs(name, groups[name])
			installed[name] = true
			for i, base := range route.Modes {
				if merged.Name != base.Name {
					continue
				}
				next := base
				next.Enabled = merged.Enabled
				next.Ref = merged.Ref
				if next.Capabilities == nil {
					next.Capabilities = map[string]bool{}
				}
				for k, v := range merged.Capabilities {
					next.Capabilities[k] = v
				}
				if merged.Title != "" {
					next.Title = merged.Title
				}
				if merged.Prompt != "" {
					next.Prompt = merged.Prompt
				}
				// Built-in legacy declarations carry old mode documents. Only a
				// native canonical declaration or a customized object may replace
				// the new canonical mode design.
				if merged.DesignRef != "" && customModeDesign(groups[name], name, merged.DesignRef) {
					next.DesignRef = merged.DesignRef
				}
				if len(merged.Workflows) > 0 {
					next.Workflows = merged.Workflows
				}
				if len(merged.Tools) > 0 {
					next.Tools = merged.Tools
				}
				if len(merged.RefDocs) > 0 {
					next.RefDocs = merged.RefDocs
				}
				if len(merged.RefRules) > 0 {
					next.RefRules = merged.RefRules
				}
				route.Modes[i] = next
				if route.Fixed == name && !next.Enabled {
					route.Fixed = ""
				}
				if fixed == "" && merged.Enabled && merged.Route == "fixed" {
					fixed = name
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

func customModeDesign(specs []modeSpec, canonical, design string) bool {
	for _, item := range specs {
		if item.spec.DesignRef != design {
			continue
		}
		if item.raw == canonical {
			return true
		}
		if design != "DesignDoc/cored-builtin/chat-modes/"+item.raw+".md" {
			return true
		}
	}
	return false
}

func defaultModes() []Mode {
	modes := []Mode{
		{Name: ModeChat, Title: "对话", Capabilities: map[string]bool{CapabilityTaskCreate: true, CapabilityCredentialInput: true, CapabilityDocEdit: true},
			Tools:     []string{ToolSandboxExec, ToolFileRead, ToolFileWrite, ToolWebFetch, ToolWebSearch, ToolContextFind, ToolTaskSubmit, ToolWorkflowRun, ToolPresentCard, ToolDocumentEdit, ToolWorkflowAuthoring, ToolCredentialInput},
			Workflows: []string{}, RefDocs: []string{"DesignDoc/cored-builtin/concepts/scheme.md"},
			Prompt: "你运行在用户授权的会话沙箱中。可调用工具完成外部检索、下载、git 分析、脚本与代码处理；内部资料读取遵循当前用户权限范围。对系统的修改默认只能通过交互提交物（文档草稿、提案、变更等）并由用户确认，不能直接改写。问答和简单查询直接完成，明确委派或需要独立跟踪的任务应优先核对执行入口。需要切换界面预设时用 ask 卡片征求用户切换。"},
		{Name: ModeChatEdit, Title: "文档编辑", Capabilities: map[string]bool{CapabilityDocEdit: true, CapabilityTaskCreate: true},
			Tools:     []string{ToolDocumentEdit, ToolWorkflowAuthoring, ToolContextFind, ToolSandboxExec, ToolTaskSubmit},
			Workflows: []string{}, RefDocs: []string{"DesignDoc/cored-builtin/concepts/workflow.md"},
			Prompt: "当前是完整文档编辑模式。先读取目标正文、版本和规则，保留未要求修改的定义，以草稿和差异预览交付，由用户确认后再保存。需要时仍可使用沙箱工具查证资料。"},
		{Name: ModeChatInstallSystem, Title: "安装组件", Capabilities: map[string]bool{CapabilityCredentialInput: true, CapabilityTaskCreate: true},
			Tools: []string{ToolContextFind, ToolCredentialInput, ToolTaskSubmit}, Workflows: []string{},
			RefDocs: []string{"DesignDoc/cored-builtin/concepts/connectorops.md"},
			Prompt:  "当前是安装系统模式：先列出可安装组件与可选安装模式，让用户选择。凭据只经专用输入框提交，安装后核对探针回执。"},
		{Name: ModeChatSystemControl, Title: "系统状态", Capabilities: map[string]bool{},
			Tools: []string{ToolContextFind}, RefDocs: []string{"DesignDoc/cored-builtin/concepts/event.md"},
			Prompt: "当前是系统状态控制台模式：围绕系统、运行、等待审批和异常状态给出可点击卡片与证据，不虚构状态。"},
	}
	for i := range modes {
		m := &modes[i]
		m.Enabled = true
		m.DesignRef = "DesignDoc/cored-builtin/chat-modes/" + m.Name + ".md"
		m.RefRules = []string{"DesignDoc/cored-builtin/concepts/rule.md"}
		if m.Workflows == nil {
			m.Workflows = []string{}
		}
	}
	return modes
}

func (r ModeRoute) Active(name string) (Mode, bool) {
	target := canonicalMode(name)
	if target == "" {
		return Mode{}, false
	}
	fixed := canonicalMode(r.Fixed)
	for _, mode := range r.Modes {
		if canonicalMode(mode.Name) == target && mode.Enabled && (fixed == "" || fixed == target) {
			return mode, true
		}
	}
	return Mode{}, false
}

// AllowsTool no longer restricts tools by mode: every enabled active preset
// shares the unified agent tool surface. Kept for older callers and gates.
func (r ModeRoute) AllowsTool(name, tool string) bool {
	if name != "" {
		_, ok := r.Active(name)
		return ok
	}
	return r.anyActive()
}

func (r ModeRoute) anyActive() bool {
	fixed := canonicalMode(r.Fixed)
	for _, mode := range r.Modes {
		if mode.Enabled && (fixed == "" || fixed == canonicalMode(mode.Name)) {
			return true
		}
	}
	return false
}

func (r ModeRoute) AllowsTask() bool { return r.anyActive() }

func (r ModeRoute) AllowsBugReport() bool { return r.anyActive() }

func (s *Service) modeAdapter() ModeAdapter {
	return ModeAdapter{Objects: s.lister(), Definitions: s.Objects, ScopeOwner: s.ModeScopeOwner}
}

// ToolsFor reports the explicitly available capabilities for a mode.
func (r ModeRoute) ToolsFor(name string) []string {
	target, fixed := canonicalMode(name), canonicalMode(r.Fixed)
	for _, mode := range r.Modes {
		if target != canonicalMode(mode.Name) || !mode.Enabled || (fixed != "" && fixed != target) {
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
// Tools are never restricted by mode; capability flags may still explicitly disable a
// specialized path (for example doc-edit: false).
func (r ModeRoute) Gate(mode, capability string) bool {
	if mode = canonicalMode(mode); mode != "" {
		m, ok := r.Active(mode)
		if !ok {
			return false
		}
		if v, present := m.Capabilities[capability]; present {
			return v
		}
		return false
	}
	return r.anyActive()
}

// allowsDocumentSuggestion respects fixed routing while keeping this path text-only.
func (r ModeRoute) allowsDocumentSuggestion() bool { return r.anyActive() }

func (r ModeRoute) prompt() string {
	var available []string
	fixed := canonicalMode(r.Fixed)
	for _, mode := range r.Modes {
		if mode.Enabled && (fixed == "" || fixed == canonicalMode(mode.Name)) {
			available = append(available, mode.Name)
		}
	}
	if r.Fixed != "" {
		return "当前会话固定使用 " + strings.Join(available, "、") + " 模式。"
	}
	return "当前对话可用模式：" + strings.Join(available, "、") + "。默认正常对话即可完成所有任务；需要改变界面预设时先征求用户同意再切换。"
}

// ResolveMode gives the stored session scope priority over a trusted host run scope.
func (s *Service) ResolveMode(ctx context.Context, id, hostScope string) (ModeRoute, error) {
	s.mu.Lock()
	sess := s.sessions()[id]
	var ref string
	scope := hostScope
	if sess != nil {
		scope = sess.Scope
		ref = sess.ChatSchemeRef
	}
	s.mu.Unlock()
	route, _, err := s.resolveChat(ctx, scope, ref)
	return route, err
}
