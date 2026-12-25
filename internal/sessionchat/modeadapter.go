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
	ModeTalk    = "talk"
	ModeDirect  = "direct"
	ModeTask    = "task"
	ModeDocEdit = "doc-edit"
	// ModeInstall 组件安装/凭据绑定引导模式（2026-12-17 用户裁定：connectops install 流程
	// 走 chat install 模式会话——gh token 录入经 credential.input，流程引导 prompt 由入口页注入）。
	ModeInstall = "install"
	// ModeDebug 记忆/上下文调试模式（2026-12-17 用户令「chat-debug-mode 的 scheme」）：
	// 每轮显式落 memory/debug 事件（命中来源锚/cacheWhy/用量/记忆正文预览）——
	// 主动验证记忆系统是否 work 的观测面。
	ModeDebug = "debug"

	CapabilityDocEdit         = "doc-edit"
	CapabilityTaskCreate      = "task-create"
	CapabilityCredentialInput = "credential-input"

	ToolWorkflowAuthoring = "workflow-authoring"
	ToolContextFind       = "context.find"
	ToolTaskSubmit        = "task.submit"
	ToolDocumentEdit      = "document.edit"
	ToolCredentialInput   = "credential.input"

	DefaultTaskWorkflow = "Workflow/global/simple-shot"
	LegacyTaskWorkflow  = "Workflow/global/default-task"
	// BugReportWorkflow chat 缺陷反馈派单锚（2026-12-17 用户裁定「chat 可以触发提交 bug」）：
	// task 模式 Workflows 追加 cored-bug-report——末节点 nodeExecute op=issue 提交 GitHub issue。
	BugReportWorkflow = "Workflow/global/cored-bug-report"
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

func (s *Service) routeMessage(ctx context.Context, route ModeRoute, text string) (ModeRoute, *ModeDecision) {
	if route.Fixed != "" {
		return route, &ModeDecision{Mode: route.Fixed, Source: "fixed"}
	}
	// 普通会话由本轮工具选择意图。只在禁用 talk 的受限配置中保留旧路由。
	if _, ok := route.Active(ModeTalk); ok {
		return route, &ModeDecision{Mode: ModeTalk, Source: "chat"}
	}
	if s.JudgeMode == nil {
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
		for _, name := range enabled {
			if decision.Mode == name {
				route.Fixed = name
				return route, &decision
			}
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
				base.Ref = "ChatMode/" + key + "/" + object.Name
				if spec.Title != "" {
					base.Title = spec.Title
				}
				if spec.Prompt != "" {
					base.Prompt = spec.Prompt
				}
				if spec.DesignRef != "" || key != "global" || object.Name != "chat-mode-"+spec.Name {
					base.DesignRef = spec.DesignRef
				}
				if spec.Workflows != nil {
					base.Workflows = spec.Workflows
				}
				if spec.Tools != nil {
					base.Tools = spec.Tools
				}
				if spec.RefDocs != nil {
					base.RefDocs = spec.RefDocs
				}
				if spec.RefRules != nil {
					base.RefRules = spec.RefRules
				}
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

func defaultModes() []Mode {
	modes := []Mode{
		{Name: ModeTalk, Capabilities: map[string]bool{}, Tools: []string{ToolContextFind}, RefDocs: []string{"DesignDoc/cored-builtin/concepts/scheme.md"},
			Prompt: "围绕用户的问题回答，先核对可读的资料，必要时询问缺失的信息。"},
		{Name: ModeDirect, Capabilities: map[string]bool{CapabilityCredentialInput: true}, Tools: []string{ToolContextFind, ToolCredentialInput}, RefDocs: []string{"DesignDoc/cored-builtin/concepts/event.md"},
			Prompt: "协助用户完成当前交互。凭据只通过专用输入框提交。"},
		{Name: ModeTask, Capabilities: map[string]bool{CapabilityTaskCreate: true}, Tools: []string{ToolTaskSubmit, ToolContextFind},
			Workflows: []string{DefaultTaskWorkflow, BugReportWorkflow}, RefDocs: []string{"DesignDoc/cored-builtin/concepts/workflow.md"}, Prompt: "核对任务目标、范围与验收条件。仅在用户明确要求派发时提交任务。缺陷反馈（报 bug）走 cored-bug-report：描述现象→judge 判定→提交 GitHub issue。"},
		{Name: ModeDocEdit, Capabilities: map[string]bool{CapabilityDocEdit: true}, Tools: []string{ToolDocumentEdit, ToolWorkflowAuthoring, ToolContextFind}, RefDocs: []string{"DesignDoc/cored-builtin/concepts/workflow.md"},
			Prompt: "先读取资料和对象规则，保留既有对象约束。新增工作流先给出可验证的草稿，等用户确认后保存。"},
		{Name: ModeInstall, Capabilities: map[string]bool{CapabilityCredentialInput: true}, Tools: []string{ToolContextFind, ToolCredentialInput}, RefDocs: []string{"DesignDoc/cored-builtin/concepts/connectorops.md"},
			Prompt: "引导用户完成组件安装与凭据绑定：核对声明面引用（secretRef），凭据只经专用输入框提交，装完用探针验证并回报结果。"},
		{Name: ModeDebug, Capabilities: map[string]bool{}, Tools: []string{ToolContextFind}, RefDocs: []string{"DesignDoc/cored-builtin/concepts/memoryscheme.md"},
			Prompt: "调试记忆与上下文装配：回答前先核对本轮 memory/debug 观测面（命中来源锚、装配门槛、字数用量），逐条引用命中的来源并说明为何命中；资料缺席时显式说明缺席原因，不编造来源。"},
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
	for _, mode := range r.Modes {
		if mode.Name == name && mode.Enabled && (r.Fixed == "" || r.Fixed == name) {
			return mode, true
		}
	}
	return Mode{}, false
}

func (r ModeRoute) AllowsTool(name, tool string) bool {
	for _, mode := range r.Modes {
		if (name == "" || name == mode.Name) && mode.Enabled &&
			(r.Fixed == "" || r.Fixed == mode.Name) && slices.Contains(mode.Tools, tool) {
			return true
		}
	}
	return false
}

func (r ModeRoute) AllowsTask() bool {
	mode, ok := r.Active(ModeTask)
	return ok && mode.Capabilities[CapabilityTaskCreate] && slices.Contains(mode.Tools, ToolTaskSubmit) &&
		(slices.Contains(mode.Workflows, DefaultTaskWorkflow) || slices.Contains(mode.Workflows, LegacyTaskWorkflow))
}

func (r ModeRoute) AllowsBugReport() bool {
	mode, ok := r.Active(ModeTask)
	return ok && mode.Capabilities[CapabilityTaskCreate] && slices.Contains(mode.Tools, ToolTaskSubmit) && slices.Contains(mode.Workflows, BugReportWorkflow)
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
