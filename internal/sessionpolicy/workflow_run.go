package sessionpolicy

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const WorkflowRunPolicy = lifecycle.WorkflowRunPolicy

// SyncFlowPolicy is the RuleScheme controlling deterministic SystemLoop
// admission, maxSyncing, queue ordering and wave gates.
const SyncFlowPolicy = lifecycle.SyncFlowPolicyName

// Policy overrides may reference a workflow in their own scope, their registered group or a shared
// global definition. A disabled or broken override must never widen the route.
func checkOneShotRef(owner, group, ref string) error {
	kind, scope, name, err := Split(ref)
	if err != nil || kind != schemelib.KindWorkflow || scope != "global" && scope != owner && (group == "" || scope != group) || strings.ContainsAny(name, ":@") {
		return errors.New("oneShotRef 必须引用本作用域、所属组或 global 的 Workflow")
	}
	return nil
}

type OneShotRoute struct {
	PolicyRef        string `json:"policyRef"`
	PolicyRevision   int64  `json:"policyRevision"`
	WorkflowRef      string `json:"workflowRef"`
	WorkflowRevision int64  `json:"workflowRevision"`
}

func ResolveOneShot(ctx context.Context, src lifecycle.Reader, system string) (OneShotRoute, error) {
	var route OneShotRoute
	if src == nil {
		return route, errors.New("未连接工作流仓库")
	}
	scope := "global"
	var rule Rule
	globalRV, err := Read(ctx, src, lifecycle.WorkflowRunPolicyRef, &rule)
	if err != nil {
		return route, err
	}
	route.PolicyRevision = globalRV
	var group string
	var candidates []string
	if system != "" && system != "global" {
		groups, err := lifecycle.LoadWorkflowGroups(ctx, src)
		if err != nil {
			return route, err
		}
		group = groups.Members[system]
		if group != "" && !groups.Groups[group] {
			return route, errors.New("系统组登记冲突")
		}
		if !catalogSegment.MatchString(system) || groups.Groups[system] {
			return route, errors.New("请指定目标系统")
		}
		if rule.SharedWorkflowsOnly == nil || !*rule.SharedWorkflowsOnly {
			candidates = append(candidates, system)
		}
		if group != "" {
			candidates = append(candidates, group)
		}
	}
	for _, candidate := range candidates {
		obj, err := src.Get(ctx, schemelib.KindRuleScheme, candidate, WorkflowRunPolicy)
		if errors.Is(err, repository.ErrNotFound) || errors.Is(err, repository.ErrNotRegistered) {
			continue
		}
		if err != nil || obj == nil {
			return route, errors.New("无法读取系统运行规则")
		}
		var override Rule
		if err := repository.DecodeObjectSpec(obj.Content, &override); err != nil {
			return route, err
		}
		if override.SharedWorkflowsOnly != nil {
			return route, errors.New("只有全局运行规则可以限制工作流归属")
		}
		scope, route.PolicyRevision, rule = candidate, obj.ResourceVersion, override
		break
	}
	route.PolicyRef = "RuleScheme/" + scope + "/" + WorkflowRunPolicy
	if rule.Enabled != nil && !*rule.Enabled {
		return route, errors.New("一次性任务已在运行规则中停用")
	}
	if scope != system {
		group = ""
	}
	if err := checkOneShotRef(scope, group, rule.OneShotRef); err != nil {
		return route, err
	}
	route.WorkflowRef = rule.OneShotRef
	kind, scope, name, _ := Split(route.WorkflowRef)
	obj, err := src.Get(ctx, kind, scope, name)
	if err != nil || obj == nil || obj.ResourceVersion < 1 {
		return route, fmt.Errorf("找不到可用的一次性入口 %s，请核对运行规则", route.WorkflowRef)
	}
	var spec struct {
		Enabled bool `yaml:"enabled"`
	}
	if repository.DecodeObjectSpec(obj.Content, &spec) != nil || !spec.Enabled {
		return route, fmt.Errorf("一次性入口 %s 未启用，请先审核绑定", route.WorkflowRef)
	}
	route.WorkflowRevision = obj.ResourceVersion
	return route, nil
}
