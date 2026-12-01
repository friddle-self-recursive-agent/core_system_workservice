// implicit_dispatch.go —— Workflow 声明子订阅 → dispatch 隐式行（issue #173）。
//
// 缺口：Workflow spec.triggers.events.types 声明订阅某事件后，路由仍只走 scheme.dispatch
// 显式表（表序首行胜出）——新 workflow 不路由，须手改 dispatch 表 + 重启（#173 实证：
// sybran-stand-user-install 装不上 GhIssueEvent 触发）。
//
// 本面（声明式路由首段）：从文档库 Workflow 声明推导**隐式 dispatch 行**
// {on: <declared type>, for: "any", dispatch: workflows/<name>}，由装配层追加在显式表
// **之后**（「dispatch 表仅做显式覆盖/优先级」——显式行在前占位，隐式行兜底；
// for 谓词词形 owner:/scope:/any 全词汇直接可用，本面零新词形）。同事件多命中行的
// 执行面去重由 TriggerHub.record 多目标路由承担（同目标同事件只拉起一次——显式行
// 已路由 gh-issue-trigger 时，其自身 triggers 声明推得的隐式行不重复拉起）。
//
// 消费口径与 validate_decl 闸门同源：types 未在 scheme.eventTypes 注册的声明过不了
// apply 闸，本面不再重复校验（诚实投影声明原样）。
package workflow

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"gopkg.in/yaml.v3"
)

// WorkflowDoc 隐式行推导输入（文档库 Workflow 对象最小投影）。
type WorkflowDoc struct {
	Scope string
	Name  string
	Raw   []byte
}

// triggerTypesDecl 声明解析形态（与 declSemantics triggers 字段同源零漂移）。
type triggerTypesDecl struct {
	Spec struct {
		Triggers struct {
			Events struct {
				Types []string `yaml:"types"`
			} `yaml:"events"`
		} `yaml:"triggers"`
	} `yaml:"spec"`
}

// ParseTriggerTypes 从 Workflow 文档原文解析 spec.triggers.events.types（表序去重保序）。
func ParseTriggerTypes(raw []byte) []string {
	var d triggerTypesDecl
	if err := yaml.Unmarshal(raw, &d); err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, t := range d.Spec.Triggers.Events.Types {
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// ImplicitDispatchRules 从 workflow 文档集推导隐式子订阅行（追加在显式表后的优先级语义；
// 未声明 triggers.types 的文档零行——声明缺席零翻转）。rows 数=声明面规模（装配锚日志用）。
func ImplicitDispatchRules(docs []WorkflowDoc) []scheme.DispatchRule {
	var out []scheme.DispatchRule
	for _, d := range docs {
		for _, typ := range ParseTriggerTypes(d.Raw) {
			out = append(out, scheme.DispatchRule{
				On:       typ,
				For:      "any",
				Dispatch: "workflows/" + d.Name,
			})
		}
	}
	return out
}
