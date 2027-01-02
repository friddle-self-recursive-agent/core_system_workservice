package sessionchat

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/agentquestions"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Only the interactive chat completion can open a dialog. Title generation,
// task submission and workflow agents have their own response protocols.
const askSchema = `{"type":"function","function":{
 "name":"ask_user_question",
 "description":"仅在需要用户作决定或缺少必要信息时提问并等待。一次列出相关问题，每题可供选择或自由填写，不要把可自行查证的事项交给用户。",
 "parameters":{"type":"object","required":["questions"],"properties":{"questions":{
  "type":"array","minItems":1,"maxItems":8,"items":{"type":"object","required":["question"],"properties":{
   "question":{"type":"string"},"header":{"type":"string"},"detail":{"type":"string"},"multiSelect":{"type":"boolean"},
   "options":{"type":"array","maxItems":12,"items":{"type":"object","required":["label"],"properties":{"label":{"type":"string"},"description":{"type":"string"}}}}
  }}
 }}}
}}`

type chatToolCall struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}
type chatAsk struct {
	Questions []agentquestions.Question `json:"questions"`
}

func (a *chatAsk) parse(raw string) error {
	if len(raw) > 48<<10 || json.Unmarshal([]byte(raw), a) != nil || len(a.Questions) == 0 || len(a.Questions) > 8 {
		return fmt.Errorf("提问格式无效")
	}
	for i := range a.Questions {
		q := &a.Questions[i]
		q.ID = fmt.Sprintf("q%d", i+1)
		q.Question = strings.TrimSpace(q.Question)
		if q.Question == "" || len(q.Options) > 12 {
			return fmt.Errorf("问题为空或选项过多")
		}
		seen := map[string]bool{}
		for j := range q.Options {
			label := strings.TrimSpace(q.Options[j].Label)
			if label == "" || seen[label] {
				return fmt.Errorf("提问选项为空或重复")
			}
			q.Options[j].Label = label
			seen[label] = true
		}
	}
	return nil
}

func (s *Service) appendReply(sess *Session, turn int, reply, model, provider string, ask *chatAsk, intent *turnIntent, documentSet bool) map[string]any {
	if intent != nil && intent.receipted {
		s.appendEvent(sess, schemelib.ChatEventTypeTurnEnd, map[string]any{"turn": turn, "reason": "completed"})
		return nil
	}
	if ask != nil && len(ask.Questions) > 0 {
		args, _ := json.Marshal(ask)
		s.appendEvent(sess, schemelib.ChatEventTypeToolCall, map[string]any{"name": "ask_user_question", "channel": "chat", "turn": turn,
			"callId": fmt.Sprintf("ask-%s-%d", sess.ID, turn), "arguments": string(args), "model": model, "provider": provider})
		return nil
	}
	assistant := map[string]any{"content": []map[string]any{{schemelib.ChatBlockFieldType: schemelib.ChatBlockTypeText, schemelib.ChatBlockFieldText: reply}}, "model": model, "provider": provider}
	intent.attach(assistant)
	if documentSet {
		assistant["documentSet"] = true
	}
	s.appendEvent(sess, schemelib.ChatEventTypeAssistantMessage, assistant)
	s.appendEvent(sess, schemelib.ChatEventTypeTurnEnd, map[string]any{"turn": turn, "reason": "completed"})
	return assistant
}

// The transcript is the durable wait state, including after a process restart.
func waitingForAnswer(sess *Session) bool {
	for i := len(sess.Events) - 1; i >= 0; i-- {
		e := sess.Events[i]
		if e.Type == schemelib.ChatEventTypeToolCall && e.Data["name"] == "ask_user_question" && e.Data["channel"] == "chat" {
			return questionIdsOf(sess.Events[i:], StringOf(e.Data["callId"])) != nil
		}
	}
	return false
}

func validAnswer(q agentquestions.Question, a agentquestions.AnswerItem) bool {
	if len(a.Selected) == 0 && strings.TrimSpace(a.Custom) == "" || !q.MultiSelect && len(a.Selected) > 1 {
		return false
	}
	labels := map[string]bool{}
	for _, o := range q.Options {
		labels[o.Label] = true
	}
	for _, v := range a.Selected {
		if !labels[v] {
			return false
		}
		delete(labels, v)
	}
	return true
}

// Preserve the original request and earlier answers even with recall disabled.
func questionContext(events []Event) string {
	var parts []string
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Type != schemelib.ChatEventTypeUserMessage {
			continue
		}
		src, _ := e.Data["source"].(map[string]any)
		switch src["kind"] {
		case "user-question-reply":
			parts = append(parts, StringOf(e.Data["answerSummary"]))
		case "user":
			raw, _ := json.Marshal(e.Data["content"])
			var blocks []struct{ Text string }
			if json.Unmarshal(raw, &blocks) == nil && len(blocks) > 0 {
				out := blocks[0].Text
				for j := len(parts) - 1; j >= 0; j-- {
					out += "\n" + parts[j]
				}
				return out
			}
			return ""
		}
	}
	return ""
}
