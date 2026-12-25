package lifecycle

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// The group owns the graph. The active system scheme can only select a
// profile for this stage and bind the Agent/AgentWorkScheme pairs it needs.
func ExpandStageWorkflow(flow, scheme *Object, system, stage string) (*Object, error) {
	return expandStageWorkflow(flow, scheme, system, stage, false)
}

func validStageRef(ref, scope string, kinds ...string) bool {
	parts := strings.Split(ref, "/")
	return len(parts) == 3 && slices.Contains(kinds, parts[0]) && (parts[1] == "global" || parts[1] == scope) && slug.MatchString(parts[2])
}

func expandStageWorkflow(flow, scheme *Object, system, stage string, inherited bool) (*Object, error) {
	if flow == nil || scheme == nil || scheme.Kind != schemelib.KindSystemScheme || scheme.Scope != system || system == "" || stage == "" || flow.Kind != schemelib.KindWorkflow {
		return nil, fmt.Errorf("阶段工作流缺少所属系统方案")
	}
	var spec, cfg Map
	if repository.DecodeObjectSpec(flow.Content, &spec) != nil || repository.DecodeObjectSpec(scheme.Content, &cfg) != nil || spec[schemelib.WorkflowFieldEnabled] != true {
		return nil, fmt.Errorf("阶段工作流或系统方案不可用")
	}
	if ref, explicit := mapping(cfg[schemelib.SystemSchemeFieldWorkflows])[stage]; (explicit || !inherited) && ref != ID(flow) {
		return nil, fmt.Errorf("系统方案没有绑定该阶段工作流")
	}
	input := mapping(mapping(cfg[schemelib.SystemSchemeFieldWorkflowInputs])[stage])
	profiles := mapping(spec[schemelib.WorkflowFieldPlanStages])
	key := text(input["profile"])
	if key == "" {
		key = stage
		if profiles[key] == nil {
			for name, raw := range profiles {
				if text(mapping(raw)["stage"]) == stage {
					if key != stage {
						return nil, fmt.Errorf("请在 workflowInputs.%s.profile 选择阶段配置", stage)
					}
					key = name
				}
			}
		}
	}
	profile := mapping(profiles[key])
	names := asList(profile["nodes"])
	edges := asList(profile["transitions"])
	if text(profile["stage"]) != stage || len(names) == 0 || len(edges) == 0 {
		return nil, fmt.Errorf("工作流缺少匹配的阶段定义 %s", stage)
	}
	nodes := map[string]Map{}
	for _, raw := range asList(spec[schemelib.WorkflowFieldPhases]) {
		n := mapping(raw)
		id := text(n["name"])
		if id == "" || nodes[id] != nil {
			return nil, fmt.Errorf("组工作流节点必须具名且唯一")
		}
		nodes[id] = n
	}
	defaults, agents := mapping(profile["agents"]), mapping(input["agents"])
	usedDefaults, usedInputs := 0, 0
	var selected []any
	for _, raw := range names {
		name := text(raw)
		n := nodes[name]
		if n == nil {
			return nil, fmt.Errorf("阶段节点不存在或重复 %s", name)
		}
		delete(nodes, name)
		if n[schemelib.WorkflowPhaseFieldUnit] == schemelib.NodeUnitAgent && n["agentRef"] == nil && n["agentWorkRef"] == nil {
			// Group defaults are shared capabilities. A system can supply its
			// own complete pair, never inherit another member's private work.
			args, common := defaults[name]
			if common {
				usedDefaults++
			}
			scope := "global"
			if override, ok := agents[name]; ok {
				args, scope = override, system
				usedInputs++
			}
			a, w := text(mapping(args)["agentRef"]), text(mapping(args)["agentWorkRef"])
			if !validStageRef(a, scope, schemelib.KindAgent) || !validStageRef(w, scope, schemelib.KindAgentWorkScheme, schemelib.KindWorkScheme) {
				return nil, fmt.Errorf("节点 %s 缺少有效的任务输入。请核对组工作流 planStages.%s.agents.%s 的公共 Agent 和工作方案，或 %s 的 workflowInputs.%s.agents.%s", name, key, name, system, stage, name)
			}
			n["agentRef"], n["agentWorkRef"] = a, w
		}
		selected = append(selected, n)
	}
	if usedInputs != len(agents) || usedDefaults != len(defaults) {
		return nil, fmt.Errorf("存在未消费的阶段 Agent 绑定")
	}
	spec[schemelib.WorkflowFieldPhases], spec[schemelib.WorkflowFieldTransitions] = selected, edges
	delete(spec, schemelib.WorkflowFieldPlanStages)
	return Body(flow.Kind, flow.Scope, flow.Name, spec, nil, flow.ResourceVersion), nil
}

// Re-read both objects on admission and restore. Never use task-provided
// fields to decide which system's private work declarations can be bound.
func ReviewedStage(ctx context.Context, src Reader, scope, name, system, stage, schemeRef string, versions map[string]int64) (*Object, error) {
	parts := strings.Split(schemeRef, "/")
	if len(parts) != 3 || parts[0] != schemelib.KindSystemScheme || parts[1] != system || !slug.MatchString(system) {
		return nil, fmt.Errorf("工作流输入的系统方案不匹配")
	}
	groups, err := LoadWorkflowGroups(ctx, src)
	if err != nil || groups.Owners[system] != system || !groups.Groups[scope] || groups.Members[system] != scope {
		return nil, fmt.Errorf("工作流与系统不在同一已登记系统组")
	}
	scheme, err := src.Get(ctx, parts[0], parts[1], parts[2])
	if err != nil || scheme == nil || scheme.ResourceVersion < 1 || versions[schemeRef] != scheme.ResourceVersion {
		return nil, fmt.Errorf("工作流的系统方案版本已变化")
	}
	flow, err := src.Get(ctx, schemelib.KindWorkflow, scope, name)
	if err != nil || flow == nil || flow.ResourceVersion < 1 || versions[ID(flow)] != flow.ResourceVersion {
		return nil, fmt.Errorf("组工作流版本已变化")
	}
	// Restore the reviewed identity even if another workflow has since
	// advertised the same stage. Never select a replacement on replay.
	return expandStageWorkflow(flow, scheme, system, stage, true)
}
