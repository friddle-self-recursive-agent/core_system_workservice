package sessionchat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// sessionActionTool reports whether the tool is executed by the service itself
// (task dispatch, workflow start, clickable cards) rather than ChatToolRunner.
func isSessionActionTool(name string) bool {
	return isChatActionTool(name)
}

// runChatAction executes a session-level tool call and records tool/call +
// tool/result events. Results are JSON text for the model; failures are
// returned as message data instead of aborting the turn.
func (s *Service) runChatAction(ctx context.Context, sess *Session, turn int, call chatToolCallRequest, model string) string {
	s.mu.Lock()
	ctx = WithChatOrigin(ctx, sess.ID)
	callID := fmt.Sprintf("tool-%s-%d-%s", sess.ID, turn, call.ID)
	sess.currentTool, sess.toolSince = call.Name, s.now().UnixMilli()
	s.appendEvent(sess, schemelib.ChatEventTypeToolCall, map[string]any{
		"name": call.Name, "channel": "tool", "turn": turn, "callId": callID,
		"arguments": clip(call.Arguments, 2000), "model": model})
	s.save(sess)
	s.mu.Unlock()

	var args map[string]any
	if strings.TrimSpace(call.Arguments) != "" {
		if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil {
			args = nil
		}
	}
	if args == nil {
		args = map[string]any{}
	}

	var out string
	switch call.Name {
	case ToolTaskSubmit:
		text := strings.TrimSpace(StringOf(args["text"]))
		if text == "" || len(text) > 12<<10 {
			out = `{"error":"task.submit 需要非空 text（不超过 12 KiB）"}`
			break
		}
		if changeAssignment(text) {
			out = jsonError("变更任务须由用户请求经目标系统授权派发，不能使用普通任务代办")
			break
		}
		if s.ChatTasks == nil {
			out = `{"error":"任务通道未接线"}`
			break
		}
		receipt, err := submitChatTask(ctx, s.ChatTasks, sess.ID, text, []string{SimpleTaskWorkflow})
		if err != nil {
			out = jsonError(err.Error())
			break
		}
		reply := receipt.message()
		s.mu.Lock()
		if receipt.EventID != "" {
			s.trackTaskLocked(sess, receipt.EventID)
		}
		s.appendEvent(sess, schemelib.ChatEventTypeAssistantTask, map[string]any{
			"taskVersion": taskVersion(text),
			"content":     []map[string]any{{schemelib.ChatBlockFieldType: schemelib.ChatBlockTypeText, schemelib.ChatBlockFieldText: reply}},
			"model":       "core-task-channel", "provider": "intake",
			"eventId": receipt.EventID, "workflow": receipt.Workflow, "run": receipt.Run,
		})
		s.save(sess)
		s.mu.Unlock()
		rawOut, _ := json.Marshal(map[string]any{"ok": true, "eventId": receipt.EventID, "workflow": receipt.Workflow, "run": receipt.Run, "message": reply})
		out = string(rawOut)

	case ToolWorkflowRun:
		name := strings.TrimSpace(StringOf(args["workflow"]))
		if !workflowToken.MatchString(name) {
			out = `{"error":"workflow.run 需要有效的 workflow 名称"}`
			break
		}
		if s.ChatWorkflows == nil {
			out = `{"error":"workflow 直触发通道未接线"}`
			break
		}
		request := strings.TrimSpace(StringOf(args["request"]))
		if params, ok := args["params"].(map[string]any); ok && len(params) > 0 {
			if raw, err := json.Marshal(params); err == nil {
				if request != "" {
					request += "\n"
				}
				request += "params: " + string(raw)
			}
		}
		run, reason, ok := s.ChatWorkflows.RunWorkflow(name, "chat:"+sess.ID+" "+clip(request, 4096))
		if !ok {
			out = jsonError("workflow 未受理：" + reason)
			break
		}
		reply := fmt.Sprintf("workflow 已触发：%s run#%d。", name, run)
		s.mu.Lock()
		s.appendEvent(sess, schemelib.ChatEventTypeAssistantWorkflow, map[string]any{
			"content": []map[string]any{{schemelib.ChatBlockFieldType: schemelib.ChatBlockTypeText, schemelib.ChatBlockFieldText: reply}},
			"model":   "core-workflow-channel", "provider": "intake",
			"workflow": name, "run": run,
		})
		s.save(sess)
		s.mu.Unlock()
		rawOut, _ := json.Marshal(map[string]any{"ok": true, "workflow": name, "run": run, "message": reply})
		out = string(rawOut)

	case ToolPresentCard:
		cards := sanitizeCards(args["cards"])
		if len(cards) == 0 {
			out = `{"error":"present_card 需要至少一张有效卡片"}`
			break
		}
		s.mu.Lock()
		s.appendEvent(sess, schemelib.ChatEventTypeAssistantObject, map[string]any{
			"cards":   cards,
			"content": []map[string]any{},
			"model":   model, "provider": "tool",
		})
		s.save(sess)
		s.mu.Unlock()
		rawOut, _ := json.Marshal(map[string]any{"ok": true, "count": len(cards)})
		out = string(rawOut)
	default:
		out = jsonError("未知动作工具 " + call.Name)
	}
	if runes := []rune(out); len(runes) > ChatToolResultClip {
		out = string(runes[:ChatToolResultClip]) + "\n…（截断）"
	}
	s.mu.Lock()
	if sess.currentTool == call.Name {
		sess.currentTool, sess.toolSince = "", 0
	}
	s.appendEvent(sess, schemelib.ChatEventTypeToolResult, map[string]any{
		"callId": callID, "name": call.Name,
		"content": []map[string]any{{schemelib.ChatBlockFieldType: schemelib.ChatBlockTypeText, schemelib.ChatBlockFieldText: out}},
	})
	s.save(sess)
	s.mu.Unlock()
	return out
}

func jsonError(msg string) string {
	b, _ := json.Marshal(map[string]any{"error": msg})
	return string(b)
}

// sanitizeCards keeps only bounded, linkable fields for transcript cards.
func sanitizeCards(raw any) []map[string]any {
	list, _ := raw.([]any)
	if len(list) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, min(len(list), 20))
	for _, item := range list {
		if len(out) >= 20 {
			break
		}
		m, _ := item.(map[string]any)
		if m == nil {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(StringOf(m["kind"])))
		switch kind {
		case "doc", "service", "task", "run", "workflow", "object", "surface":
		default:
			continue
		}
		card := map[string]any{"kind": kind}
		for _, key := range []string{"title", "summary", "ref", "kindName", "scope", "name", "workflow", "state"} {
			if v := strings.TrimSpace(StringOf(m[key])); v != "" && len(v) <= 512 {
				card[key] = v
			}
		}
		if run, ok := m["run"].(float64); ok && run > 0 {
			card["run"] = int64(run)
		}
		out = append(out, card)
	}
	return out
}
