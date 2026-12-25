// tasktemplate_admit.go —— TaskTemplate 声明面准入（apply 闸 ③b4 同族）：
// 字段/输出键闭合、类型词表、枚举取值、提示词占位符覆盖（concepts/task-template.md）。
// dry-run 与实际执行同闸门（与 admitAliasDecl 同阶段同口径）。
package apply

import (
	"encoding/json"
	"fmt"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// admitTaskTemplateDecl TaskTemplate 对象准入：契约形态校验（字段/输出/占位符）。
func (e *Engine) admitTaskTemplateDecl(o *repository.Object) error {
	if o == nil || o.Kind != schemelib.KindTaskTemplate {
		return nil
	}
	specBytes, err := json.Marshal(specOfRaw(o.Content))
	if err != nil || len(specBytes) == 0 || string(specBytes) == "null" {
		return fmt.Errorf("TaskTemplate spec 缺席或形态不符")
	}
	doc := &schemelib.TaskTemplateSpec{}
	if json.Unmarshal(specBytes, doc) != nil {
		return fmt.Errorf("TaskTemplate spec 缺席或形态不符")
	}
	if err := sessionpolicy.ValidateTaskContract(doc); err != nil {
		return err
	}
	return nil
}
