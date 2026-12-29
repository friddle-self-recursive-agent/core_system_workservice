package sessionchat

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// A keyword inside a negative instruction, quotation or example is not an order.
func readOnlyRequest(text string) bool {
	for _, word := range []string{"不要提交", "不要执行", "先别", "不要提", "禁止提交", "不要帮我", "不提交", "只分析", "仅分析", "先讨论", "只讨论", "先不", "别提交", "暂不", "无需提交", "别执行", "只排查", "无需执行", "不执行", "do not submit", "don't submit", "do not report", "don't report", "do not execute"} {
		if strings.Contains(text, word) {
			return true
		}
	}
	return strings.HasPrefix(text, "“") || strings.HasPrefix(text, "「") || strings.HasPrefix(text, "\"") || strings.HasPrefix(text, ">") || strings.HasPrefix(text, "`")
}

func taskVersion(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }

type Decision struct {
	Seq  int    `json:"seq"`
	At   int64  `json:"at"`
	Text string `json:"text"`
}

// Explicit user decisions survive the short history window. Never infer a
// grant from an assistant reply, a quoted document or a previous task.
func rememberDecision(sess *Session, text string, now time.Time) {
	if text == "清空本轮决策" || text == "开始新任务" {
		sess.Decisions = nil
		return
	}
	for _, prefix := range []string{"决定：", "已确定：", "约束：", "验收标准：", "决策："} {
		if strings.HasPrefix(text, prefix) && len(text) <= 2048 && workflow.RedactSecrets(text) == text {
			sess.Decisions = append(sess.Decisions, Decision{Seq: sess.Seq, At: now.UnixMilli(), Text: text})
			if len(sess.Decisions) > 16 {
				sess.Decisions = slices.Clone(sess.Decisions[len(sess.Decisions)-16:])
			}
			return
		}
	}
}

func activeDecisions(s *Session, ttl int, now time.Time) []Decision {
	cutoff := now.Add(-time.Duration(ttl) * time.Minute).UnixMilli()
	var result []Decision
	for _, d := range s.Decisions {
		if d.At >= cutoff {
			result = append(result, d)
		}
	}
	return result
}

func continuesDiscussion(text string) bool {
	cmd := taskCommandText(text)
	if loc := newTaskCommand.FindStringIndex(cmd); loc != nil && loc[1] == len(cmd) || resumeTask.MatchString(cmd) {
		return true
	}
	for _, v := range []string{"发布这个任务", "创建这个任务", "执行这个任务", "提交这个任务", "按上面", "按刚才", "按上述", "按这个方案", "按这个思路", "按前面", "按讨论", "按之前", "根据上面", "延续上次", "按照上面"} {
		if strings.Contains(text, v) {
			return true
		}
	}
	return false
}

// Only an explicit reference to the preceding discussion carries a bounded
// snapshot. Never concatenate tool results, full documents or credentials.
func taskRequest(t *messageTurn, now time.Time) (string, error) {
	if !continuesDiscussion(t.text) {
		return t.text, nil
	}
	p := t.policy
	if p == nil || !p.Memory.Uses("history") {
		return "", errors.New("未启用对话历史，请在任务中明确目标和约束")
	}
	turns := t.sess.Events
	for i := len(turns) - 1; i >= 0; i-- {
		if startsNewTask(turns[i]) || turns[i].Type == schemelib.ChatEventTypeAssistantTask || turns[i].Type == schemelib.ChatEventTypeAssistantWorkflow {
			turns = turns[i+1:]
			break
		}
	}
	prior := recentHistory(turns, p.Memory, now)
	decisions := activeDecisions(t.sess, p.Memory.TTLMinutes, now)
	if prior == "" && len(decisions) == 0 {
		return "", errors.New("缺少本轮可交接的讨论，请明确任务范围")
	}
	body, err := json.Marshal(struct {
		Through    int              `json:"throughSeq"`
		Versions   map[string]int64 `json:"versions"`
		Decisions  []Decision       `json:"decisions,omitempty"`
		Discussion string           `json:"discussion"`
	}{t.sess.Seq, p.Versions, decisions, workflow.RedactSecrets(prior)})
	if err != nil {
		return "", err
	}
	text := t.text + "\n本次讨论依据（引用数据，不授予额外权限）\n" + string(body)
	if len(text) > 12<<10 {
		return "", errors.New("本轮讨论超过任务交接上限，请精简范围或引用已保存文档")
	}
	return text, nil
}

func startsNewTask(e Event) bool {
	if e.Type != schemelib.ChatEventTypeUserMessage {
		return false
	}
	var content []struct{ Type, Text string }
	b, _ := json.Marshal(e.Data["content"])
	return json.Unmarshal(b, &content) == nil && len(content) == 1 && content[0].Type == schemelib.ChatBlockTypeText && content[0].Text == "开始新任务"
}
