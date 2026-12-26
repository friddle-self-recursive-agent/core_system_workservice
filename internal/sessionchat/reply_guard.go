package sessionchat

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// The completion endpoint sends no tools. Model-generated markup is never
// an instruction to the host, even when the named tool exists in another mode.
var errUnexecutedCall = errors.New("模型返回了工具调用，当前对话未执行该调用，也未得到有效回复。请重试。")

const unexecutedCall = "unexecuted_tool_call"

var dsmlCall = regexp.MustCompile(`(?i)<\s*/?\s*[|｜]\s*[|｜]\s*DSML\s*[|｜]\s*[|｜]\s*(?:(?:tool_|function_)?calls?|invoke|parameter)\b`)

func checkedReply(text string, err error) (string, error) {
	if err != nil {
		return "", err
	}
	if dsmlCall.MatchString(text) {
		return "", errUnexecutedCall
	}
	return text, nil
}

func failedTurn(turn any, err error) map[string]any {
	data := map[string]any{"turn": turn, "reason": "error"}
	if errors.Is(err, errUnexecutedCall) {
		data["code"] = unexecutedCall
	}
	return data
}

// Before validation was introduced a text completion could be persisted as
// assistant/message + completed. Project that exact failure on reads only.
// Preserve event IDs, audit data, cursor semantics and genuine tool events.
func leakedReply(ev Event) bool {
	if ev.Type != schemelib.ChatEventTypeAssistantMessage {
		return false
	}
	var text strings.Builder
	add := func(block map[string]any) {
		if block[schemelib.ChatBlockFieldType] == schemelib.ChatBlockTypeText {
			text.WriteString(StringOf(block[schemelib.ChatBlockFieldText]))
		}
	}
	switch blocks := ev.Data["content"].(type) {
	case []map[string]any:
		for _, block := range blocks {
			add(block)
		}
	case []any: // Reloaded from JSON.
		for _, raw := range blocks {
			if block, ok := raw.(map[string]any); ok {
				add(block)
			}
		}
	}
	return dsmlCall.MatchString(text.String())
}

func projectReplies(events []Event, scope string) {
	for i := range events {
		ev := &events[i]
		if !leakedReply(*ev) {
			projectPreview(ev, scope)
			continue
		}
		ev.Type = schemelib.ChatEventTypeNoticeError
		ev.Data = map[string]any{"message": errUnexecutedCall.Error(), "code": unexecutedCall}
		if i+1 < len(events) && events[i+1].Type == schemelib.ChatEventTypeTurnEnd {
			end := &events[i+1]
			end.Data = failedTurn(end.Data["turn"], errUnexecutedCall)
		}
	}
}

type completionChoice struct {
	FinishReason string `json:"finish_reason"`
	Message      struct {
		Content         string            `json:"content"`
		Reasoning       *string           `json:"reasoning_content"` // deepseek 思考档：多轮工具环必须原样回传
		ToolCalls       []json.RawMessage `json:"tool_calls"`
		FunctionCall    *json.RawMessage  `json:"function_call"`
		Annotations     []chatAnnotation  `json:"annotations"`       // 服务端联网搜索引用（DeepSeek）
		ServerToolCalls []json.RawMessage `json:"server_tool_calls"` // 服务端搜索/读链调用记录（仅诊断）
	} `json:"message"`
}

func (c completionChoice) reply() (string, error) {
	if len(c.Message.ToolCalls) != 0 || c.Message.FunctionCall != nil ||
		c.FinishReason == "tool_calls" || c.FinishReason == "function_call" {
		return "", errUnexecutedCall
	}
	text := strings.TrimSpace(c.Message.Content)
	if text == "" {
		return "", errors.New("模型回了空内容（可能是推理档 token 用尽）")
	}
	text = withCitationSources(text, c.Message.Annotations)
	return checkedReply(text, nil)
}
