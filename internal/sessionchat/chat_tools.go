// chat_tools.go —— chat 回合只读工具接线（会话零执行 ≠ 会话零工具，sessiontools 闸门
// 在装配侧：ChatMode.tools 声明 ∩ 执行面 Supports 才进 LLM tools；执行类永不出现）。
// 2026-12-25 sc-20261224-142217-2830 实证：只声明不接线=模型连环反问用户（工具在册但
// completeChat 从未下发执行回路）。本面把声明的只读 op 真正下发为 function tools，
// 执行经 ChatToolRunner（cored 装配侧实现——直接打进程内读面，不走 HTTP 自环）。
package sessionchat

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// maxChatToolRounds 单回合工具环上限（防模型连环检索拖死回合；每轮执行若干只读 op）。
const maxChatToolRounds = 4

// ChatToolRunner 会话只读工具执行面（cored 装配侧注入；nil=不启用工具环）。
// Run 返回注入回模型的文本（JSON 形态）；错误也以文本回执（模型可见并如实告知，
// 不整回合失败——只读查询失败不该炸掉用户回合）。
type ChatToolRunner interface {
	Supports(name string) bool
	Run(ctx context.Context, name, arguments string) (string, error)
}

// IsReadTool reports whether a tool is declared by the read-only chat protocol.
// The executor still checks availability and scope for each invocation.
func IsReadTool(name string) bool {
	_, ok := chatReadOnlySchemas[name]
	return ok
}

// chatToolSchemas 声明工具的 function schema（未知名/执行面不支持=跳过；ask_user_question
// 由 askSchema 单独随行）。顺序稳定（按 mode.Tools 声明序），便于回归断言。
func (s *Service) chatToolSchemas(tools []string) []json.RawMessage {
	if s.ChatTools == nil || len(tools) == 0 {
		return nil
	}
	var out []json.RawMessage
	for _, name := range tools {
		raw, ok := chatReadOnlySchemas[name]
		if !ok {
			continue
		}
		out = append(out, json.RawMessage(raw))
	}
	return out
}

const chatToolResultClip = 8000

var chatReadOnlySchemas = map[string]string{
	"context.find":  `{"type":"function","function":{"name":"context_find","description":"按关键词检索系统在册资料（ServiceDesc/SystemScheme/Agent/Provider/设计文档等），返回命中对象与相关度。回答系统/对象相关问题前先用本工具核对，不要向用户反问系统里已有的信息。","parameters":{"type":"object","required":["q"],"properties":{"q":{"type":"string","description":"检索关键词（如对象名、系统名）"},"tags":{"type":"array","items":{"type":"string"},"description":"可选标签过滤（tagType:tag 形态）"},"k":{"type":"integer","description":"返回条数，缺省 8"}}}}}`,
	"run.read":      `{"type":"function","function":{"name":"run_read","description":"读 workflow run 运行状态（列表或单条详情）。查询某系统/工作流跑没跑、成没成时使用。","parameters":{"type":"object","required":[],"properties":{"workflow":{"type":"string","description":"按工作流名过滤（如 drama-novel-development）"},"run":{"type":"integer","description":"按运行编号查单条详情（给出时忽略 workflow）"},"limit":{"type":"integer","description":"列表条数上限，缺省 5"}}}}}`,
	"event.read":    `{"type":"function","function":{"name":"event_read","description":"读事件归档（按类型/主体过滤），核对某件事是否发生过。","parameters":{"type":"object","required":[],"properties":{"type":{"type":"string","description":"事件类型过滤（如 ChatTaskSubmitted）"},"involved":{"type":"string","description":"主体锚过滤（kind/scope/name 形态）"},"limit":{"type":"integer","description":"条数上限，缺省 10"}}}}}`,
	"provider.read": `{"type":"function","function":{"name":"provider_read","description":"读模型 Provider 树（池/账号/健康状态）。","parameters":{"type":"object","required":[],"properties":{}}}}`,
	"secret.status": `{"type":"function","function":{"name":"secret_status","description":"读秘密库状态（名称与更新时刻清单；绝不返回秘密值）。核对某凭据是否在册时使用。","parameters":{"type":"object","required":[],"properties":{}}}}`,
	// log.read：ChatMode 有声明但本部署执行面未接线的 op——schema 照发（模型
	// 幻觉调用有处可落），执行时返回 {"error":"未接线"} 回执，不再走「不可执行调用」重试
	//（2026-12-25 sc-20261225-040515-7591 实证：重试口径让模型否认自己刚拿到的查询结果）。
	"ops.read": `{"type":"function","function":{"name":"ops_read","description":"查询全局 ConnectorOps 已登记的操作名。仅查目录，不能执行或证明在线。","parameters":{"type":"object","required":[],"properties":{"connector":{"type":"string","description":"连接器名称关键词"},"limit":{"type":"integer","description":"条数上限"}}}}}`,
	"log.read": `{"type":"function","function":{"name":"log_read","description":"读运行日志。","parameters":{"type":"object","required":[],"properties":{"limit":{"type":"integer","description":"条数上限"}}}}}`,
}

// chatToolCall 一条模型工具调用请求（解析后的扁平形态；Name 空=目录外幻觉调用）。
type chatToolCallRequest struct {
	ID        string
	Name      string
	WireName  string // 模型侧原始函数名（回放 tool 消息用）
	Arguments string
}

// parseChatToolCalls 从 completion message 提取目录内的只读工具调用（形态不合规=丢弃）。
func parseChatToolCalls(raw []json.RawMessage) []chatToolCallRequest {
	out := parseChatToolCallsFull(raw)
	filtered := out[:0]
	for _, c := range out {
		if c.Name != "" {
			filtered = append(filtered, c)
		}
	}
	return filtered
}

// parseChatToolCallsFull 全量解析（含目录外调用——Name 空 + WireName 原名，调用方兜底应答）。
// 线上函数名=下划线形态（context_find——OpenAI 兼容端点禁点号），命中目录才回译 op 名。
func parseChatToolCallsFull(raw []json.RawMessage) []chatToolCallRequest {
	var out []chatToolCallRequest
	for _, item := range raw {
		var call chatToolCall
		if json.Unmarshal(item, &call) != nil || call.Type != "" && call.Type != "function" {
			continue
		}
		if call.Function.Name == "" || call.Function.Name == "ask_user_question" {
			continue
		}
		req := chatToolCallRequest{ID: call.ID, WireName: call.Function.Name, Arguments: call.Function.Arguments}
		if op, ok := chatToolWireNames[call.Function.Name]; ok {
			req.Name = op
		}
		out = append(out, req)
	}
	return out
}

// rawAssistantCalls 幻觉调用的 assistant.tool_calls 行（id/name/arguments 原样回放）。
func rawAssistantCalls(calls []chatToolCallRequest) []map[string]any {
	out := make([]map[string]any, 0, len(calls))
	for _, c := range calls {
		out = append(out, map[string]any{"id": c.ID, "type": "function",
			"function": map[string]string{"name": c.WireName, "arguments": c.Arguments}})
	}
	return out
}

// chatToolWireNames 线上函数名 → 目录 op 名（schema 名与执行面同源推导）。
var chatToolWireNames = func() map[string]string {
	out := make(map[string]string, len(chatReadOnlySchemas))
	for op := range chatReadOnlySchemas {
		out[strings.ReplaceAll(op, ".", "_")] = op
	}
	return out
}()

// runChatTool 执行单个只读 op 并落 tool/call + tool/result 事件（调用方不持锁）。
func (s *Service) runChatTool(ctx context.Context, sess *Session, turn int, call chatToolCallRequest, model string) string {
	s.mu.Lock()
	callID := fmt.Sprintf("tool-%s-%d-%s", sess.ID, turn, call.ID)
	s.appendEvent(sess, schemelib.ChatEventTypeToolCall, map[string]any{
		"name": call.Name, "channel": "tool", "turn": turn, "callId": callID,
		"arguments": clip(call.Arguments, 2000), "model": model})
	s.save(sess)
	s.mu.Unlock()

	out, err := s.ChatTools.Run(ctx, call.Name, call.Arguments)
	if err != nil {
		out = fmt.Sprintf(`{"error":%q}`, err.Error())
	}
	if runes := []rune(out); len(runes) > chatToolResultClip {
		out = string(runes[:chatToolResultClip]) + "\n…（截断）"
	}

	s.mu.Lock()
	s.appendEvent(sess, schemelib.ChatEventTypeToolResult, map[string]any{
		"callId": callID, "name": call.Name,
		"content": []map[string]any{{schemelib.ChatBlockFieldType: schemelib.ChatBlockTypeText, schemelib.ChatBlockFieldText: out}}})
	s.save(sess)
	s.mu.Unlock()
	return out
}

// declaredChatTools 取本回合模式声明的可执行只读工具（含 ask 之外的真实执行面交集）。
func declaredChatTools(mode Mode) []string {
	out := []string{}
	for _, t := range mode.Tools {
		if IsReadTool(t) && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// chatToolInstruction 工具环回合的系统指令补语（只在工具环启用时追加）。
func chatToolInstruction() string {
	return "\n已接入只读查询工具（context.find/run.read/event.read/ops.read/provider.read/secret.status 中启用的子集）。" +
		"系统里已有的事实先用工具查证再回答，不要向用户反问可自行查证的信息；查不到就明说缺口，不得编造。"
}

// toolMessages 把模型工具调用与其回执转成对话消息（OpenAI 形态——assistant.tool_calls + tool 行）。
// reasoning 非空时随 assistant 行回传（deepseek 思考档多轮硬性要求——缺失回 400）。
func toolMessages(calls []chatToolCallRequest, results []string, reasoning string) ([]map[string]any, []map[string]any) {
	assistant := map[string]any{"role": "assistant"}
	if strings.TrimSpace(reasoning) != "" {
		assistant["reasoning_content"] = reasoning
	}
	raw := make([]map[string]any, 0, len(calls))
	for _, call := range calls {
		name := call.WireName
		if name == "" {
			name = call.Name
		}
		raw = append(raw, map[string]any{"id": call.ID, "type": "function",
			"function": map[string]string{"name": name, "arguments": call.Arguments}})
	}
	assistant["tool_calls"] = raw
	tolls := make([]map[string]any, 0, len(results))
	for i, call := range calls {
		content := ""
		if i < len(results) {
			content = results[i]
		}
		tolls = append(tolls, map[string]any{"role": "tool", "tool_call_id": call.ID, "content": content})
	}
	return []map[string]any{assistant}, tolls
}

func toolCallNames(calls []chatToolCallRequest) string {
	names := make([]string, 0, len(calls))
	for _, c := range calls {
		names = append(names, c.Name)
	}
	return strings.Join(names, ",")
}
