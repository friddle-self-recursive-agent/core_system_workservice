// machine_admit.go —— #430 remote 声明面准入（apply 闸 ③b 同族）：
//   - Provider 对象：子类型词形闸（scheme.ValidateProviderSubtypeSpec——machine/daemon
//     内置+注册表扩展；未知 type fail-closed；machine 型 endpoint/secretRef 词形在此）；
//   - 任意 kind 的 spec.remote: {provider: <name>} 引用闸（#430 词形②）：指向 Provider
//     存在且 type=machine，否则词形可见拒绝（ErrSpecInvalid——400 直达作者）。
//
// dry-run 与真执行同闸门（与 admitRequires 同阶段同口径）。
package apply

import (
	"context"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// admitMachineDecl #430 machine 声明面准入（Provider 子类型 + remote 引用）。
func (e *Engine) admitMachineDecl(o *repository.Object, spec map[string]any) error {
	if spec == nil {
		return nil
	}
	// ① Provider 对象：子类型词形闸（未知 type fail-closed；machine endpoint/secretRef）。
	if o != nil && o.Kind == "Provider" {
		if err := scheme.ValidateProviderSubtypeSpec(spec); err != nil {
			return err
		}
	}
	// ② remote 引用闸：存在且 type=machine。
	refs := scheme.RemoteRefsOfSpec(spec)
	if len(refs) == 0 {
		return nil
	}
	if e.Repo == nil {
		// 读面缺席=不误杀（与 RequiresResolver 缺席同口径——词形已过，存在性判定留装配面）。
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
			obj, err := e.Repo.Get(ctx, "Provider", sc, name)
			if err != nil || obj == nil {
				continue
			}
			if decl, ok := scheme.ParseProviderMachineDecl(obj.Content); ok {
				return decl.Subtype, true
			}
			// 在册但非 machine|daemon 词形：读子类型词返回（remote 闸据此拒绝非 machine 引用）。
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
