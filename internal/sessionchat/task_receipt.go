package sessionchat

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// A quoted request inside a design conversation should stay in that draft.
// A leading task command takes priority when the selected mode allows tasks.
func explicitTaskSubmission(text string) bool {
	text = strings.TrimSpace(text)
	return (strings.HasPrefix(text, "提交任务") || strings.HasPrefix(text, "执行任务")) && IsTaskSubmission(text)
}

type TaskReceipt struct {
	EventID, Workflow string
	Run               int64
}

func (r TaskReceipt) message() string {
	if r.Run > 0 {
		return fmt.Sprintf("已关联工作流 %s，运行 #%d。事件 %s。", r.Workflow, r.Run, r.EventID)
	}
	return "事件已提交，等待工作流回执。事件 " + r.EventID
}

type taskSubmitter interface {
	SubmitChatTask(context.Context, string, string) (TaskReceipt, error)
}

type modeTaskSubmitter interface {
	SubmitModeTask(context.Context, string, string, []string) (TaskReceipt, error)
}

func submitChatTask(ctx context.Context, publisher ChatTaskPublisher, session, text string, workflows []string) (TaskReceipt, error) {
	if live, ok := publisher.(modeTaskSubmitter); ok {
		return live.SubmitModeTask(ctx, session, text, workflows)
	}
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
