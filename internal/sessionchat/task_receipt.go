package sessionchat

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var talkPrefix = regexp.MustCompile(`(?i)^(?:纯聊天|/chat)(?:[[:space:],，:：。]|$)`)

// A quoted command in an explicit conversation is data, including in a draft session.
func explicitTalk(text string) bool { return talkPrefix.MatchString(strings.TrimSpace(text)) }

func DryTask(text string) (string, bool) {
	for _, cmd := range []string{"预检任务", "/dry-run"} {
		if tail, ok := strings.CutPrefix(strings.TrimSpace(text), cmd); ok {
			body := strings.TrimSpace(tail)
			if !explicitTaskSubmission(body) {
				body = "提交任务 " + body
			}
			return strings.TrimSpace(body), true
		}
	}
	return text, false
}

// A quoted request inside a design conversation should stay in that draft.
// A leading task command takes priority when the selected mode allows tasks.
func explicitTaskSubmission(text string) bool {
	text = strings.TrimSpace(text)
	return (strings.HasPrefix(text, "提交任务") || strings.HasPrefix(text, "执行任务")) && IsTaskSubmission(text)
}

type TaskReceipt struct {
	EventID, Workflow string
	Preflight         string
	DryRun, Blocked   bool
	Run               int64
}

func (r TaskReceipt) message() string {
	if r.Blocked {
		return "预检未通过，未创建运行。" + r.Preflight
	}
	if r.DryRun {
		return "预检通过，未创建运行。" + r.Preflight
	}
	if r.Preflight != "" {
		p := r.Preflight
		r.Preflight = ""
		return "预检通过。" + p + "\n" + r.message()
	}
	if r.Run > 0 {
		return fmt.Sprintf("已关联工作流 %s，运行 #%d。事件 %s。", r.Workflow, r.Run, r.EventID)
	}
	return "事件已提交，等待工作流回执。事件 " + r.EventID
}

type taskSubmitter interface {
	SubmitChatTask(context.Context, string, string) (TaskReceipt, error)
}

func submitChatTask(ctx context.Context, publisher ChatTaskPublisher, session, text string) (TaskReceipt, error) {
	if live, ok := publisher.(taskSubmitter); ok {
		return live.SubmitChatTask(ctx, session, text)
	}
	if publisher != nil {
		if id, ok := publisher.PublishChatTask(session, text); ok && id != "" {
			return TaskReceipt{EventID: id}, nil
		}
	}
	return TaskReceipt{}, errors.New("任务未派发，请检查 ChatTaskSubmitted 的注册和工作流绑定")
}
