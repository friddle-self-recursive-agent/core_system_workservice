package sessionchat

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type templateModeRequirement = schemelib.TemplateSpecChatModesItem

// scopeModeRequirements follows the installed system's current template. The
// scope registry supplies the owner when a business scope is a system alias.
func (a ModeAdapter) scopeModeRequirements(ctx context.Context, systemScope string) ([]templateModeRequirement, error) {
	if a.Definitions == nil || a.ScopeOwner == nil || systemScope == "global" || systemScope == "builtin" {
		return nil, nil
	}
	owner := a.ScopeOwner(systemScope)
	if owner == "" {
		return nil, nil
	}
	service, err := a.Definitions.Get(ctx, schemelib.KindServiceDesc, owner, owner)
	if errors.Is(err, repository.ErrNotRegistered) {
		return nil, nil
	}
	if errors.Is(err, repository.ErrNotFound) || errors.Is(err, repository.ErrScope) {
		// Some installed system manifests use a distinct physical scope.
		service, err = a.findChatModeService(ctx, owner)
	}
	if err != nil {
		return nil, fmt.Errorf("读取安装系统 %s 的对话模式要求: %w", owner, err)
	}
	if service == nil {
		return nil, nil
	}
	var serviceSpec struct {
		TemplateRef string `yaml:"chatModeTemplateRef"`
	}
	if err := repository.DecodeObjectSpec(service.Content, &serviceSpec); err != nil {
		return nil, fmt.Errorf("解析安装系统 %s 的对话模式模板: %w", owner, err)
	}
	ref := strings.TrimSpace(serviceSpec.TemplateRef)
	if ref == "" {
		return nil, nil
	}
	templateName, ok := strings.CutPrefix(ref, schemelib.KindTemplate+"/global/")
	if !ok || templateName == "" || strings.ContainsAny(templateName, "/\\ \t\r\n") {
		return nil, fmt.Errorf("系统 %s 的 chatModeTemplateRef 须为 Template/global/<name>", owner)
	}
	tpl, err := a.Definitions.Get(ctx, schemelib.KindTemplate, "global", templateName)
	if err != nil {
		return nil, fmt.Errorf("系统 %s 的对话模式模板 %s 不可读: %w", owner, ref, err)
	}
	if tpl == nil {
		return nil, fmt.Errorf("系统 %s 的对话模式模板 %s 缺席", owner, ref)
	}
	var templateSpec schemelib.TemplateSpec
	if err := repository.DecodeObjectSpec(tpl.Content, &templateSpec); err != nil {
		return nil, fmt.Errorf("解析对话模式模板 %s: %w", ref, err)
	}
	if templateSpec.AppliesTo != "servicedesc" {
		return nil, fmt.Errorf("对话模式模板 %s 须声明 appliesTo: servicedesc", ref)
	}
	return templateSpec.ChatModes, nil
}

func (a ModeAdapter) findChatModeService(ctx context.Context, owner string) (*repository.Object, error) {
	services, err := a.Objects.List(ctx, schemelib.KindServiceDesc, "")
	if err != nil {
		return nil, err
	}
	var match *repository.Object
	for _, service := range services {
		if service == nil || service.Name != owner {
			continue
		}
		if match != nil {
			return nil, fmt.Errorf("多份 ServiceDesc 声明使用同一系统名 %s", owner)
		}
		match = service
	}
	return match, nil
}

func (r *ModeRoute) applyTemplateRequirements(requirements []templateModeRequirement, installed map[string]bool) error {
	seen := map[string]bool{}
	for _, requirement := range requirements {
		name := string(requirement.Mode)
		if seen[name] {
			return fmt.Errorf("对话模式模板重复声明 %s", name)
		}
		seen[name] = true
		found := false
		for i := range r.Modes {
			mode := &r.Modes[i]
			if mode.Name != name {
				continue
			}
			found = true
			level := requirement.Level
			if level == "" {
				level = scheme.RequireLevelMust
			}
			switch level {
			case scheme.RequireLevelMust:
				if !installed[name] || !mode.Enabled {
					return fmt.Errorf("作用域 %s 缺少已安装且启用的必选对话模式 %s", r.Scope, name)
				}
			case scheme.RequireLevelOptional:
				mode.Enabled = installed[name] && mode.Enabled
			case scheme.RequireLevelDisable:
				mode.Enabled = false
			default:
				return fmt.Errorf("对话模式 %s 的模板要求 %q 无效", name, level)
			}
			mode.Level = string(level)
			if !mode.Enabled && r.Fixed == name {
				r.Fixed = ""
			}
			break
		}
		if !found {
			return fmt.Errorf("对话模式模板包含未注册的模式 %q", name)
		}
	}
	return nil
}
