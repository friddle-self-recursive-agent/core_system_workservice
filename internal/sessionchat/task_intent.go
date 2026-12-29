package sessionchat

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// Classify only the current user's own words. A quoted command, a question
// or a request to discuss the change must not become a tool permission.
var (
	discussionStart   = regexp.MustCompile(`^(?:请(?:帮我)?|帮我|麻烦)?(?:先|仅|只|只是)?(?:讨论|分析|评估|解释|设计|举例|假设|假如|如果|看看|描述|如何|怎么|为什么|能否|能不能|是否|比如|示例|文档里|用户说|请问|能帮我分析|打个比方|已完成|已修复|已经|刚刚|how |why |what |can |could |do not |don't )`)
	negativeDirective = regexp.MustCompile(`(?:不要|别|无需|不必|不需要|暂不|禁止|取消)\s*(?:创建\s*(?:任务|task)|建单|提交|派发|执行|运行|做|改|修|启动|自动执行)`)
	questionEnd       = regexp.MustCompile(`(?:吗|么|呢|如何|怎么样|怎么做|多久|可不可以)[。.！!\s]*$|[？?][。！!\s]*$`)
	// New command forms require a word boundary or a verb. In particular,
	// "创建任务的原理" and "创建任务按钮" are not submit requests.
	newTaskCommand = regexp.MustCompile(`^(?:(?:创建|新建|提交|执行|建)\s*(?:一?个)?\s*(?:任务|task)|(?:create|submit|run)\s+(?:a\s+)?task)(?:$|[\s，,：:。！!]+|然后|并|去|来|帮我)`)
	taskQuestion   = regexp.MustCompile(`^(?:的|流程|原理|条件|失败|报错|状态|按钮|功能|接口|为什么|如何|怎么|是否|能否|需要|有什么|示例|示范|examples?\b|failed\b|status\b)`)
	taskAtEnd      = regexp.MustCompile(`(?:^|[。；;，,\n])\s*(?:让(?:这|该)(?:个)?(?:任务|需求)(?:成功)?|请|帮我)?(?:创建|提交)\s*(?:任务|task)\s*(?:(?:然后|并)(?:完成|执行|处理))?$`)
	resumeTask     = regexp.MustCompile(`^按(?:照)?(?:上面|刚才|之前|前面|上述|这个)(?:说的|的)?(?:方案|思路|讨论)?(?:直接)?(?:做|执行|实施|落实|开始|开发|修复|实现)$|^修复$`)
	fixDiscussion  = regexp.MustCompile(`^修复(?:的|了|完成|失败|结果|进度|前的|后的|方案|记录|状态|原理|流程)|(?:要多久|为什么|是怎么|是什么|是什么意思|怎么回事|是否完成|怎么办|的方法|的步骤|的方案|的原因)$`)
	fixCommand     = regexp.MustCompile(`^(?:修复|修好|修一下|修下|fix\s+).+|(?:^|[，,。；;\n])\s*(?:请|帮我)?(?:修一下|修下|修好|修复一下)$`)
	changeGoal     = regexp.MustCompile(`(?:修复|修改|改成|改为|实现|新增|增加|接入|上线|部署|自动|定期|定时|\b(?:implement|deploy|fix|update)\b).+`)
	checkGoal      = regexp.MustCompile(`(?:测试|验证|实测|验收)(?:下|一下|一遍|看看)|(?:再|并|然后|做|跑|需要|完成|做个)\s*(?:跑|做|通过)?(?:回归|单元|集成)?(?:测试|验证|实测|验收)|(?:测试|验证|实测|验收)$|\b(?:and|then)\s+(?:test|verify)\b`)
)

func discussionOnly(text string) bool {
	m := strings.ToLower(strings.TrimSpace(text))
	if readOnlyRequest(m) || discussionStart.MatchString(m) || negativeDirective.MatchString(m) || questionEnd.MatchString(m) {
		return true
	}
	cmd := taskCommandText(m)
	if loc := newTaskCommand.FindStringIndex(cmd); loc != nil && taskQuestion.MatchString(strings.TrimSpace(cmd[loc[1]:])) {
		return true
	}
	return cmd == "" || fixDiscussion.MatchString(cmd) || strings.ContainsAny(m, "“「")
}

func taskCommandText(text string) string {
	return strings.TrimRight(commandText(text), "。！!. \t\r\n")
}

func shortTaskCommand(cmd string) bool {
	if loc := newTaskCommand.FindStringIndex(cmd); loc != nil {
		rest := strings.TrimSpace(cmd[loc[1]:])
		return !taskQuestion.MatchString(rest)
	}
	return taskAtEnd.MatchString(cmd) || resumeTask.MatchString(cmd)
}

// A requested change plus a concrete acceptance action is a delegation,
// even when the first sentence asks the agent to find the implementation.
// This is not an authorization to mutate a system or to run a named workflow.
func changeAssignment(text string) bool {
	cmd := taskCommandText(text)
	if cmd == "" || discussionOnly(text) || strings.ContainsAny(cmd, "“”「」\"`") {
		return false
	}
	if prefix := newTaskCommand.FindStringIndex(cmd); prefix != nil {
		cmd = strings.TrimSpace(cmd[prefix[1]:])
	}
	if fixDiscussion.MatchString(cmd) {
		return false
	}
	if fixCommand.MatchString(cmd) || cmd == "修复" {
		return true
	}
	goal := changeGoal.FindStringIndex(cmd)
	return goal != nil && checkGoal.MatchString(cmd[goal[0]:])
}

// For compound requests with an acceptance step but no explicit command,
// let the configured judge interpret the whole message before the tool loop.
// Never send history, referenced documents, attachments or partial requests.
func (s *Service) judgeChange(ctx context.Context, t *messageTurn, channel messageChannel) *ModeDecision {
	if channel != channelChat || s.JudgeMode == nil || t.decision == nil || t.decision.Source != "chat" || !t.tasksAllowed() {
		return nil
	}
	if t.sess.DocumentDraft != nil || t.sess.Draft != nil || t.sess.Workflow != nil || t.sess.EditorRef != "" ||
		t.fileContext != "" || t.recipient != nil || len(t.references.Sources) > 0 {
		return nil
	}
	text := strings.TrimSpace(t.text)
	if discussionOnly(text) || strings.ContainsAny(text, "\"`?？") || !strings.ContainsAny(text, "。；，,;\n") ||
		len([]rune(text)) > 1600 || !checkGoal.MatchString(strings.ToLower(text)) || workflow.RedactSecrets(text) != text {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	decision, err := s.JudgeMode(ctx, []string{ModeChat, ModeTask}, text)
	if err != nil || decision.Mode != ModeTask || decision.Confidence == nil || *decision.Confidence < 0.9 || *decision.Confidence > 1 {
		return nil
	}
	decision.Source = "intent-judge"
	return &decision
}
