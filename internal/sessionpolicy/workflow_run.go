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

// Policy overrides may reference a workflow in their own system scope, an
// ancestor system scope covering it, or a shared global definition. A disabled
// or broken override must never widen the route.
func checkOneShotRef(systems lifecycle.WorkflowSystems, owner, ref string) error {
	kind, scope, name, err := Split(ref)
	if err != nil || kind != schemelib.KindWorkflow || strings.ContainsAny(name, ":@") {
		return errors.New("oneShotRef 必须引用本系统作用域、祖先系统作用域或 global 的 Workflow")
	}
	if scope == "global" {
		return nil
	}
	if owner == "global" || scope == owner {
		if owner == "global" {
			return errors.New("全局规则的 oneShotRef 只能引用 global 的 Workflow")
		}
		return nil
	}
	ownerSystem := systems.ScopeSystem(owner)
	if ownerSystem == "" {
		ownerSystem = owner
	}
	if systems.Tree.Has(scope) && systems.Tree.Contains(scope, ownerSystem) {
		return nil
	}
	return errors.New("oneShotRef 必须引用本系统作用域、祖先系统作用域或 global 的 Workflow")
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
	var systems lifecycle.WorkflowSystems
	var candidates []string
	if system != "" && system != "global" {
		systems, err = lifecycle.LoadWorkflowSystems(ctx, src)
		if err != nil {
			return route, err
		}
		if !catalogSegment.MatchString(system) || !systems.Tree.Has(system) {
			return route, errors.New("请指定已登记的目标系统")
		}
		chain := systems.Tree.Chain(system)
		restricted := rule.SharedWorkflowsOnly != nil && *rule.SharedWorkflowsOnly
		for _, candidate := range chain {
			if restricted && !systems.Shared(candidate) {
				continue
			}
			candidates = append(candidates, candidate)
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
	if err := checkOneShotRef(systems, scope, rule.OneShotRef); err != nil {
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
