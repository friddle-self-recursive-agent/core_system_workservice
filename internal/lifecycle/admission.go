package lifecycle

import (
	"context"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sysref"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func SystemOf(ref string) string {
	parts := strings.Split(strings.TrimSpace(ref), "/")
	for i, p := range parts {
		if p == "systems" && i+1 < len(parts) {
			return parts[i+1]
		}
	}
	if len(parts) >= 3 {
		if parts[0] == schemelib.KindServiceDesc {
			return parts[2]
		}
		return parts[1]
	}
	return parts[0]
}

func (g *Graph) ResolveSystem(name string, sch *scheme.Scheme) string {
	if s, ok := g.System(name); ok && s.Source == schemelib.KindServiceDesc {
		return name
	}
	owners := WorkflowAliases{}
	for _, sys := range g.Systems {
		if sys.Source == schemelib.KindServiceDesc {
			owners.Add(text(g.specs[sys.Root][schemelib.ServiceDescFieldWorkflowScope]), sys.Name)
		}
	}
	if owner := owners[name]; owner != "" {
		return owner
	}
	if alias, ok := sch.ScopeSystem(name); ok {
		return alias
	}
	return name
}

// Manual, event, timer, replay and task starts share this gate.
// Only the lifecycle dispatcher can supply an approved receipt.
func Admission(ctx context.Context, r Reader, sch *scheme.Scheme, changeSystem, involved, event string, refs ...string) string {
	if event == schemelib.EventTypeSystemChannel {
		return "系统变动只允许通过 ChangePlan 审批后执行"
	}
	if sch == nil || !sch.ReadAdmitted(schemelib.KindChangePlan) {
		return ""
	}
	keys := map[string]bool{}
	workflows := map[string]bool{}
	for _, ref := range append(refs, changeSystem, involved) {
		if strings.HasPrefix(ref, "Workflow/global/") {
			workflows[ref] = true
		}
		name := SystemOf(ref)
		if name == "" || name == "global" || name == "builtin" {
			continue
		}
		keys[name] = true
		if alias, ok := sch.ScopeSystem(name); ok {
			keys[alias] = true
		}
	}
	// A global workflow can still belong to a system through a scheme binding.
	if len(workflows) > 0 && changeSystem == "" {
		for _, kind := range []string{schemelib.KindSystemScheme, schemelib.KindChangeScheme} {
			rows, err := r.List(ctx, kind, "")
			if err != nil {
				return "无法读取工作流所属方案"
			}
			for _, o := range rows {
				if o == nil || o.Scope == "global" {
					continue
				}
				spec, err := sysref.Fields(o.Content)
				if err != nil {
					return "无法核对工作流归属"
				}
				for _, v := range mapping(spec[schemelib.SystemSchemeFieldWorkflows]) {
					if workflows[text(v)] {
						keys[o.Scope] = true
					}
				}
			}
		}
	}
	if len(keys) == 0 {
		return ""
	}
	rows, err := r.List(ctx, schemelib.KindServiceDesc, "")
	if err != nil {
		return "无法核对系统登记"
	}
	var states map[string]SystemStatus
	approved := false
	for _, o := range rows {
		if o == nil {
			continue
		}
		spec, err := sysref.Fields(o.Content)
		if !keys[o.Name] && !keys[text(spec[schemelib.ServiceDescFieldWorkflowScope])] {
			continue
		}
		if err != nil {
			return "无法核对系统声明"
		}
		if states == nil {
			states, err = Statuses(ctx, r)
			if err != nil {
				return "无法核对系统状态"
			}
		}
		st, ok := states[o.Name]
		if !ok {
			st = InitialStatus(spec)
		}
		rule, _ := scheme.SystemRule(st.State)
		if rule.Execution == "change" && o.Name == changeSystem && involved != "" && involved == st.Receipt {
			approved = true
			continue
		}
		// A shared workflow scope (for example the short-drama tree root) is
		// not the system being changed. Once a ChangePlan is bound to
		// changeSystem, its approved receipt is the authority; a queued or
		// waiting scope owner must not block the descendant's stage.
		if changeSystem != "" && o.Name != changeSystem {
			continue
		}
		if rule.Execution != "normal" {
			return fmt.Sprintf("系统 %s 为 %s，禁止直接启动流程", o.Name, st.State)
		}
	}
	if changeSystem != "" && !approved {
		return "系统计划已失效"
	}
	return ""
}
