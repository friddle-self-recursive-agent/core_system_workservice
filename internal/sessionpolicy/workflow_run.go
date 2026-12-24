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

const WorkflowRunPolicy = "workflow_run_policy"

// Policy overrides may reference a workflow in their own scope or a shared
// global definition. A disabled or broken override must never widen the route.
func checkOneShotRef(owner, ref string) error {
	kind, scope, name, err := Split(ref)
	if err != nil || kind != schemelib.KindWorkflow || scope != "global" && scope != owner || strings.ContainsAny(name, ":@") {
		return errors.New("oneShotRef 必须引用本作用域或 global 的 Workflow")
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
	var group string
	if system != "" && system != "global" {
		groups, err := lifecycle.LoadWorkflowGroups(ctx, src)
		if err != nil {
			return route, err
		}
		group = groups.Members[system]
		if group != "" && !groups.Groups[group] {
			return route, errors.New("系统组登记冲突")
		}
	}
	if group != "" {
		obj, err := src.Get(ctx, schemelib.KindRuleScheme, group, WorkflowRunPolicy)
		switch {
		case errors.Is(err, repository.ErrNotFound), errors.Is(err, repository.ErrNotRegistered):
		case err != nil || obj == nil:
			return route, errors.New("无法读取系统运行规则")
		default:
			if err := repository.DecodeObjectSpec(obj.Content, &rule); err != nil {
				return route, err
			}
			scope, route.PolicyRevision = group, obj.ResourceVersion
		}
	}
	route.PolicyRef = "RuleScheme/" + scope + "/" + WorkflowRunPolicy
	if scope == "global" {
		var err error
		route.PolicyRevision, err = Read(ctx, src, route.PolicyRef, &rule)
		if err != nil {
			return route, err
		}
	}
	if rule.Enabled != nil && !*rule.Enabled {
		return route, errors.New("一次性任务已在运行规则中停用")
	}
	if err := checkOneShotRef(scope, rule.OneShotRef); err != nil {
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
