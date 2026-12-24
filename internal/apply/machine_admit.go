// machine_admit.go —— #430 remote 声明面准入（apply 闸 ③b 同族）：
//   - Provider 对象：子类型形态闸（scheme.ValidateProviderSubtypeSpec——machine/daemon
//     内置+注册表扩展；未知 type fail-closed；machine 型 endpoint/secretRef 形态在此）；
//   - 任意 kind 的 spec.remote: {provider: <name>} 引用闸（#430 形态②）：指向 Provider
//     存在且 type=machine，否则形态可见拒绝（ErrSpecInvalid——400 直达作者）。
//
// dry-run 与实际执行同闸门（与 admitRequires 同阶段同口径）。
package apply

import (
	"context"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// admitMachineDecl #430 machine 声明面准入（Provider 子类型 + remote 引用）。
func (e *Engine) admitMachineDecl(ctx context.Context, o *repository.Object, spec map[string]any) error {
	if spec == nil {
		return nil
	}
	// ① Provider 对象：子类型形态闸（未知 type fail-closed；machine endpoint/secretRef）。
	if o != nil && o.Kind == schemelib.KindProvider {
		if err := scheme.ValidateProviderSubtypeSpec(spec); err != nil {
			return err
		}
	}
	// ② remote 引用闸：存在且 type=machine。
	refs := scheme.RemoteRefsOfSpec(spec)
	if o != nil && o.Kind == schemelib.KindProvider && repository.ScopedRuntimeObject(o.Kind, o.Scope) {
		if spec[schemelib.ProviderFieldRemote] != nil && len(refs) == 0 {
			return fmt.Errorf("Provider remote requires a fully qualified machine reference")
		}
		return e.validateMachineDependencies(ctx, refs, map[string]bool{"Provider/" + o.Scope + "/" + o.Name: true})
	}

	if len(refs) == 0 {
		return nil
	}
	if e.Repo == nil {
		// 读面缺席=不误杀（与 RequiresResolver 缺席同口径——形态已过，存在性判定留装配面）。
		return nil
	}
	lookup := e.machineProviderLookup(o)
	if err := scheme.ValidateRemoteRefs(refs, lookup); err != nil {
		return err
	}
	return nil
}

// machineProviderLookup Provider 读面投影（name→子类型词）：
// 先查 global（Provider storage=global/providers/<name>.yaml），缺席再查对象自身 scope。
func (e *Engine) machineProviderLookup(o *repository.Object) scheme.MachineProviderLookup {
	return func(name string) (string, bool) {
		ctx := context.Background()
		scopes := []string{"global"}
		if o != nil && strings.TrimSpace(o.Scope) != "" && o.Scope != "global" {
			scopes = append(scopes, o.Scope)
		}
		for _, sc := range scopes {
			obj, err := e.Repo.Get(ctx, schemelib.KindProvider, sc, name)
			if err != nil || obj == nil {
				continue
			}
			if decl, ok := scheme.ParseProviderMachineDecl(obj.Content); ok {
				return decl.Subtype, true
			}
			// 在册但非 machine|daemon 形态：读子类型词返回（remote 闸据此拒绝非 machine 引用）。
			if spec := scheme.SpecOfYAMLDoc(obj.Content); spec != nil {
				if sub, err := scheme.ProviderSubtypeOf(spec); err == nil && sub != "" {
					return sub, true
				}
			}
			return "", true // 在册但子类型缺席——非 machine，remote 闸拒绝
		}
		return "", false
	}
}

// validateMachineDependencies verifies the declared machine ancestry within the caller's effective scopes.
func (e *Engine) validateMachineDependencies(ctx context.Context, refs []scheme.RemoteRef, ancestors map[string]bool) error {
	for _, ref := range refs {
		target, prefixed := strings.CutPrefix(ref.Provider, "Provider/")
		end := strings.LastIndexByte(target, '/')
		if !prefixed || end <= 0 || end == len(target)-1 {
			return fmt.Errorf("machine Provider reference must include its scope")
		}
		if ancestors[ref.Provider] || len(ancestors) >= 16 {
			return fmt.Errorf("cyclic or excessively deep Provider dependency")
		}
		scope, name := target[:end], target[end+1:]
		if e.Repo == nil || !repository.DocumentAllowed(ctx, scope, "read") {
			return fmt.Errorf("machine Provider is unavailable in the requested scope")
		}
		object, err := e.Repo.Get(ctx, schemelib.KindProvider, scope, name)
		if err != nil || object == nil {
			return fmt.Errorf("machine Provider is unavailable in the requested scope")
		}
		decl, ok := scheme.ParseProviderMachineDecl(object.Content)
		if !ok || decl.Subtype != scheme.ProviderSubtypeMachine {
			return fmt.Errorf("remote Provider dependency must reference a machine")
		}
		ancestors[ref.Provider] = true
		err = e.validateMachineDependencies(ctx, scheme.RemoteRefsOfSpec(scheme.SpecOfYAMLDoc(object.Content)), ancestors)
		delete(ancestors, ref.Provider)
		if err != nil {
			return err
		}
	}
	return nil
}
