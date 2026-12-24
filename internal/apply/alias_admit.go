// alias_admit.go —— Alias 声明面准入（apply 闸 ③b” 同族）：
//   - spec.target 须为 Kind/scope/name 三段引用；
//   - 目标 kind 必须是已注册的实体 kind，且不得为 Alias（禁嵌套——concepts/alias.md，
//     装配面另有同语义闸，双闸口径一致）。
//
// dry-run 与实际执行同闸门（与 admitMachineDecl 同阶段同口径）。
package apply

import (
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// admitAliasDecl Alias 对象准入：目标引用形态 + 禁嵌套 + 目标 kind 已注册。
func (e *Engine) admitAliasDecl(o *repository.Object) error {
	if o == nil || o.Kind != schemelib.KindAlias {
		return nil
	}
	spec := specOfRaw(o.Content)
	raw, _ := spec[schemelib.AliasFieldTarget].(string)
	parts := strings.Split(strings.TrimSpace(raw), "/")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return fmt.Errorf("Alias target 须为 Kind/scope/name 三段引用")
	}
	if parts[0] == schemelib.KindAlias {
		return fmt.Errorf("Alias 不可指向 Alias（禁嵌套——concepts/alias.md）")
	}
	registered := false
	for _, k := range schemelib.BuiltinKinds() {
		if strings.EqualFold(k, parts[0]) {
			registered = true
			break
		}
	}
	if !registered {
		return fmt.Errorf("Alias target kind %s 未注册", parts[0])
	}
	return nil
}
