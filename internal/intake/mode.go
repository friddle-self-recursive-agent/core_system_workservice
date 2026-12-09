// mode.go —— 对话三模式判定与路由（#407，R-UX-16 @ core_design rule_ux.md e0f9246）。
//
// 规则面：对话入口默认=裸对话（零前置假设）；模式判定是 agent 职责，不是入口预设——
// **禁止 chat 默认上来就确定改文档**（此前 Turn 空 kind 缺省挂 Proposal 会话即此违规面，
// 已废除：edit-doc 模式必须显式指明 kind 或沿用既有会话）。
//
// 三模式：
//  1. chat-direct 直接对话——问答/澄清/授权操作（如 #406 开启前置检查的凭据录入引导，
//     裸 agent 直答直办落 secretstore，不经任务/文档通路；不进三段式）；
//  2. submit-task 提交任务——干活/提交任务 → 建 run/issue 通路；
//  3. edit-doc 改文档——修改文档/scheme → Apply 通路（三段式=模式 2/3 的内部会话形态）。
//
// 判错可一句话纠正（「这就是聊天」/「帮我提个任务」），纠正不丢单不丢稿——既有会话
// 保持原样，仅模式词翻转（Turn 消费面据此不删会话不清字段）。
package intake

import "strings"

// 模式词形（R-UX-16 单点声明——请求面 mode 字段与响应面 mode/routed 同源）。
const (
	IntakeModeChatDirect = "chat-direct" // 直接对话（问答/澄清/授权——零通路挂载）
	IntakeModeSubmitTask = "submit-task" // 提交任务（run/issue 通路）
	IntakeModeEditDoc    = "edit-doc"    // 改文档/scheme（Apply 通路）
)

// modeCorrectionWords 纠正词形表（一句话纠正不改判据面——新增口头禅只扩本表）。
var modeCorrectionWords = map[string][]string{
	IntakeModeChatDirect: {"这就是聊天", "纯聊天", "只是聊天", "随便聊聊", "就聊天"},
	IntakeModeSubmitTask: {"提个任务", "提交任务", "建个任务", "帮我提", "开个任务"},
	IntakeModeEditDoc:    {"改文档", "修改文档", "改 scheme", "更新文档", "改下文档"},
}

// RouteMode 模式判定（#407 单点）：
//   - declared 显式声明恒优先（agent/前端已判=不覆判）；
//   - 纠正词形次之（判错一句话纠正）；
//   - kind 显式声明=用户已选文档路径 → edit-doc；
//   - 其余（kind 空）=chat-direct 缺省（裸对话——入口零前置假设）。
//
// 返回 (mode, routed 路由去向词)：direct=本 face 直答不建文档会话；task=建 run/issue
// 通路（工作流侧）；doc=Apply 通路（本 face 文档会话）。
func RouteMode(declared, msg, kind string) (mode, routed string) {
	switch strings.TrimSpace(declared) {
	case IntakeModeChatDirect:
		return IntakeModeChatDirect, "direct"
	case IntakeModeSubmitTask:
		return IntakeModeSubmitTask, "task"
	case IntakeModeEditDoc:
		return IntakeModeEditDoc, "doc"
	case IntakeModeSupplyChainChange:
		return IntakeModeSupplyChainChange, RoutedSupplyChain
	case IntakeModeWorkflowCreation:
		return IntakeModeWorkflowCreation, RoutedWorkflowCreation
	}
	m := strings.TrimSpace(msg)
	for modeName, words := range modeCorrectionWords {
		for _, w := range words {
			if w != "" && strings.Contains(m, w) {
				mode = modeName
				break
			}
		}
		if mode != "" {
			break
		}
	}
	if mode != "" {
		switch mode {
		case IntakeModeChatDirect:
			return IntakeModeChatDirect, "direct"
		case IntakeModeSubmitTask:
			return IntakeModeSubmitTask, "task"
		case IntakeModeEditDoc:
			return IntakeModeEditDoc, "doc"
		case IntakeModeSupplyChainChange:
			return IntakeModeSupplyChainChange, RoutedSupplyChain
		}
	}
	// #415 供给端变更子型：句式词形判定（agent/executor/供给端/改成——中英混排）。
	// 命中=路由专用 plan 模板（不建普通 Proposal）；declared 显式声明在上面 case 消费。
	if _, ok := MatchSupplyChainChange(m); ok {
		return IntakeModeSupplyChainChange, RoutedSupplyChain
	}
	// #422 对话创建 workflow 子型：句式词形判定（创建词 × 工作流词——中英混排）。
	// 命中=路由对象化草稿通路（Proposal/WorkflowDesign 草稿创建，不落 chat-direct）。
	if _, ok := MatchWorkflowCreation(m); ok {
		return IntakeModeWorkflowCreation, RoutedWorkflowCreation
	}
	if strings.TrimSpace(kind) != "" {
		return IntakeModeEditDoc, "doc"
	}
	return IntakeModeChatDirect, "direct"
}
