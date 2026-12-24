package main

import (
	"context"
	"errors"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

func qualifiedRuntimeRef(ref, kind string) (scope, name string, ok bool) {
	address, qualified := strings.CutPrefix(ref, kind+"/")
	split := strings.LastIndexByte(address, '/')
	if !qualified || split <= 0 || split == len(address)-1 {
		return "", "", false
	}
	return address[:split], address[split+1:], true
}

func (b *nodeExecuteBridge) workflowResourceContext(ctx context.Context, run workflow.RunRecord) (context.Context, bool) {
	perm := b.runtimePermission.Load()
	if b.repo == nil || b.sch == nil || perm == nil || run.WorkflowScope == "" || run.Agent == "" {
		return ctx, false
	}
	var agent *repository.Object
	if scope, name, ok := qualifiedRuntimeRef(run.Agent, schemelib.KindAgent); ok {
		agent, _ = b.repo.Get(ctx, schemelib.KindAgent, scope, name)
	} else {
		agents, err := b.repo.List(ctx, schemelib.KindAgent, "")
		if err != nil {
			return ctx, false
		}
		for _, candidate := range agents {
			if candidate.Name != run.Agent {
				continue
			}
			if agent != nil {
				return ctx, false
			}
			agent = candidate
		}
	}
	withAccess := agentDocumentContext(ctx, agent, b.sch, perm)
	return withAccess, repository.DocumentAllowed(withAccess, run.WorkflowScope, "call")
}

func agentDocumentContext(ctx context.Context, agent *repository.Object, sch *scheme.Scheme, perm *permission.System) context.Context {
	if agent == nil || sch == nil || perm == nil {
		return repository.WithDocumentAccess(ctx, "", nil)
	}
	var declaration struct {
		Spec struct {
			Roles []string `yaml:"roles"`
		} `yaml:"spec"`
	}
	if yaml.Unmarshal(agent.Content, &declaration) != nil || len(declaration.Spec.Roles) == 0 {
		return repository.WithDocumentAccess(ctx, "", nil)
	}
	subject := permission.Subject{User: "Agent/" + agent.Scope + "/" + agent.Name, Roles: declaration.Spec.Roles}
	return repository.WithDocumentAccess(ctx, subject.ID(), func(scope, action string) bool {
		system, ok := sch.ScopeSystem(scope)
		return ok && perm.Check(subject, "systems/"+system, action, permission.ByRole) == nil &&
			perm.Check(subject, scope, action, permission.ByRole) == nil
	})
}

func (b *nodeExecuteBridge) workflowCredential(ctx context.Context, run workflow.RunRecord, op, name, ref string) (string, error) {
	providerRef, useProvider := strings.CutPrefix(ref, "provider:")
	if !useProvider && !strings.HasPrefix(ref, "secret:document/") {
		if b.secrets == nil {
			return "", errors.New("NodeExecution 秘密库不可用")
		}
		return runtimeSecret(withRunSystem(ctx, run), b.secrets, ref)
	}
	if b.documentSecrets == nil {
		return "", errors.New("数据库凭据解析未配置")
	}
	ctx, allowed := b.workflowResourceContext(ctx, run)
	if !allowed {
		return "", errors.New("工作流主体缺少运行资源权限")
	}
	scope := run.WorkflowScope
	if useProvider {
		if name != "kubeconfig" || op != "inspect" && op != "verify" {
			return "", errors.New("集群 Provider 只供核对和验证节点使用")
		}
		var objectName string
		var ok bool
		scope, objectName, ok = qualifiedRuntimeRef(providerRef, schemelib.KindProvider)
		if !ok || !repository.DocumentAllowed(ctx, scope, "read") || !repository.DocumentAllowed(ctx, scope, "call") {
			return "", errors.New("工作流主体无法使用集群 Provider")
		}
		object, err := b.repo.Get(ctx, schemelib.KindProvider, scope, objectName)
		if err != nil || object == nil {
			return "", errors.New("集群 Provider 不可用")
		}
		spec := scheme.SpecOfYAMLDoc(object.Content)
		if owner, present := spec[schemelib.ProviderFieldSystem]; present {
			if system, ok := owner.(string); !ok || !providerAllowed(withRunSystem(ctx, run), system) {
				return "", errors.New("Provider 不属于当前系统")
			}
		}
		if err := b.checkProviderMachines(ctx, providerRef, spec, make(map[string]bool)); err != nil {
			return "", err
		}
		config, _ := spec[schemelib.ProviderFieldConfig].(map[string]any)
		ref, _ = config["kubeconfigRef"].(string)
	}
	return b.documentSecrets.Resolve(ref, scope, repository.DocumentAllowed(ctx, scope, "call"))
}

func (b *nodeExecuteBridge) checkProviderMachines(ctx context.Context, ref string, spec map[string]any, ancestors map[string]bool) error {
	if spec == nil || ancestors[ref] || len(ancestors) >= 16 {
		return errors.New("Provider 依赖无法解析")
	}
	refs := scheme.RemoteRefsOfSpec(spec)
	if spec[schemelib.ProviderFieldRemote] != nil && len(refs) == 0 {
		return errors.New("Provider 上游机器声明无效")
	}
	ancestors[ref] = true
	defer delete(ancestors, ref)
	for _, remote := range refs {
		scope, name, ok := qualifiedRuntimeRef(remote.Provider, schemelib.KindProvider)
		if !ok || !repository.DocumentAllowed(ctx, scope, "read") || !repository.DocumentAllowed(ctx, scope, "call") {
			return errors.New("工作流主体无法使用 Provider 上游机器")
		}
		object, err := b.repo.Get(ctx, schemelib.KindProvider, scope, name)
		if err != nil || object == nil {
			return errors.New("Provider 上游机器不可用")
		}
		decl, ok := scheme.ParseProviderMachineDecl(object.Content)
		if !ok || decl.Subtype != scheme.ProviderSubtypeMachine {
			return errors.New("Provider 上游引用必须是 machine")
		}
		if err := b.checkProviderMachines(ctx, remote.Provider, scheme.SpecOfYAMLDoc(object.Content), ancestors); err != nil {
			return err
		}
	}
	return nil
}
