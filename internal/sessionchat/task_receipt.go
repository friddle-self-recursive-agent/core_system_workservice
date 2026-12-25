package sessionchat

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// A quoted request inside a design conversation should stay in that draft.
// A leading task command takes priority when the selected mode allows tasks.
func explicitTaskSubmission(text string) bool {
	text = strings.TrimSpace(text)
	return researchTask(text) || (strings.HasPrefix(text, "提交任务") || strings.HasPrefix(text, "执行任务")) && IsTaskSubmission(text)
}

// Recognize an explicit repository research assignment even with the URL
// first. A link, a quoted command or a question alone never opens a run.
var researchCommand = regexp.MustCompile(`^(请帮我|帮我|麻烦|请)(调研|研究|评估|分析)(一下)?[[:space:]]*(这个|该|此)?(项目|仓库|代码库|开源项目)`)
var repoLink = regexp.MustCompile(`^https://github\.com/[a-z0-9][a-z0-9-]{0,38}/[a-z0-9_-][a-z0-9._-]*/?$`)

func researchTask(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	if commandText(text) == "" || strings.ContainsAny(text, "？?") {
		return false
	}
	for _, w := range []string{"不要", "不必", "无需", "先别", "举例", "示例", "比如", "假如", "假设", "能不能", "仅讨论", "不派发", "请勿", "暂缓", "暂时不", "不用", "先不", "不需要"} {
		if strings.Contains(text, w) {
			return false
		}
	}
	words := strings.Fields(text)
	if len(words) < 2 {
		return false
	}
	first := strings.ReplaceAll(words[0], `https\://`, "https://")
	if !repoLink.MatchString(first) || strings.Contains(first, "..") {
		return false
	}
	command := strings.Join(words[1:], " ")
	end := researchCommand.FindStringIndex(command)
	if end == nil {
		return false
	}
	rest := strings.TrimSpace(command[end[1]:])
	return !strings.HasPrefix(rest, "吗") && !strings.HasPrefix(rest, "么") && !strings.HasPrefix(rest, "是否")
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
