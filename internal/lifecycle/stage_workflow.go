package lifecycle

import (
	"context"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// The group owns the graph. The active system scheme can only select a
// profile for this stage and bind the Agent/AgentWorkScheme pairs it needs.
func ExpandStageWorkflow(flow, scheme *Object, system, stage string) (*Object, error) {
	if flow == nil || scheme == nil || scheme.Kind != schemelib.KindSystemScheme || scheme.Scope != system || system == "" || stage == "" || flow.Kind != schemelib.KindWorkflow {
		return nil, fmt.Errorf("阶段工作流缺少所属系统方案")
	}
	var spec, cfg Map
	if repository.DecodeObjectSpec(flow.Content, &spec) != nil || repository.DecodeObjectSpec(scheme.Content, &cfg) != nil || spec[schemelib.WorkflowFieldEnabled] != true || mapping(cfg[schemelib.SystemSchemeFieldWorkflows])[stage] != ID(flow) {
		return nil, fmt.Errorf("系统方案没有绑定该阶段工作流")
	}
	input := mapping(mapping(cfg[schemelib.SystemSchemeFieldWorkflowInputs])[stage])
	key := text(input["profile"])
	if key == "" {
		key = stage
	}
	profile := mapping(mapping(spec[schemelib.WorkflowFieldPlanStages])[key])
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
	agents := mapping(input["agents"])
	used := 0
	var selected []any
	for _, raw := range names {
		name := text(raw)
		n := nodes[name]
		if n == nil {
			return nil, fmt.Errorf("阶段节点不存在或重复 %s", name)
		}
		delete(nodes, name)
		if n[schemelib.WorkflowPhaseFieldUnit] == schemelib.NodeUnitAgent && n["agentRef"] == nil && n["agentWorkRef"] == nil {
			args := mapping(agents[name])
			a, w := text(args["agentRef"]), text(args["agentWorkRef"])
			valid := func(ref string, kinds ...string) bool {
				p := strings.Split(ref, "/")
				if len(p) != 3 || (p[1] != "global" && p[1] != system) || !slug.MatchString(p[2]) {
					return false
				}
				for _, k := range kinds {
					if p[0] == k {
						return true
					}
				}
				return false
			}
			if !valid(a, "Agent") || !valid(w, "AgentWorkScheme", "WorkScheme") {
				return nil, fmt.Errorf("节点 %s 缺少有效的当前系统或全局 Agent 与工作方案引用", name)
			}
			n["agentRef"], n["agentWorkRef"] = a, w
			used++
		}
		selected = append(selected, n)
	}
	if used != len(agents) {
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
	return ExpandStageWorkflow(flow, scheme, system, stage)
}
