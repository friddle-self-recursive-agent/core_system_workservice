// task_binding.go —— 节点任务契约载荷（concepts/task-template.md）。
//
// 节点 Params.task 指定模板与键值，resolveWorker 解析为 TaskBinding：值经字段
// schema 校验、模板按摘要钉扎；契约随工作载荷下发（Agent 按格式接收），回执按
// 声明输出键校验（返回）。远程执行机可经 GET /v1/task-templates/{name} 拉取同一份契约。
package workflow

import "github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"

// TaskBinding 一次任务下发的契约载荷。
type TaskBinding struct {
	Ref    string                      `json:"ref"`              // TaskTemplate/<scope>/<name>；内置兜底模板同样给出规范引用形态
	Digest string                      `json:"digest"`           // 契约摘要（内置模板=其规范 JSON 的 sha256），变更即失效重装配
	Values map[string]any              `json:"values,omitempty"` // 经字段 schema 校验的键值输入
	Prompt string                      `json:"prompt,omitempty"` // promptTemplate 渲染后的任务文本
	Spec   *schemelib.TaskTemplateSpec `json:"spec,omitempty"`   // 契约本体（回执输出校验用）
}
