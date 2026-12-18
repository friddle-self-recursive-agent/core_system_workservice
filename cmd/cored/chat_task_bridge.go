// Chat 任务先按当前 Scheme 校验，再由事件总线分发并关联运行回执。
package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// chatTaskBridge sessionchat → eventpub 桥（sessionchat.ChatTaskPublisher 实现）。
type chatTaskBridge struct {
	check taskCheck
	audit func(ctx context.Context, sid, scope string, run workflow.RunRecord) (string, bool)
	runs  *workflow.RunLog
	pub   *eventpub.Publisher
	sch   *scheme.Scheme
	logf  func(string, ...any)
}

// newChatTaskBridge 构建桥（pub/sch 任一缺席=nil——通道关断，装配锚可见）。
func newChatTaskBridge(pub *eventpub.Publisher, sch *scheme.Scheme, logf func(string, ...any)) *chatTaskBridge {
	if pub == nil || sch == nil {
		if logf != nil {
			logf("cored: chat 任务直达通道=off（publisher/scheme 缺席——任务句式回执「通道未接线」诚实形态）")
		}
		return nil
	}
	if _, err := sch.LookupEventType(sessionchat.ChatTaskEventType); err != nil && logf != nil {
		logf("cored: ChatTaskSubmitted 未注册，等待有效路由配置")
	}
	return &chatTaskBridge{pub: pub, sch: sch, logf: logf}
}

// PublishChatTask sessionchat.ChatTaskPublisher 实现：发布一条 chat 任务直达事件。
// ok=false=关断形态（publisher/类型缺席/总线拒绝——调用方如实回执，不降级纯聊天）。
func (b *chatTaskBridge) PublishChatTask(sessionID, text string) (string, bool) {
	return b.publishPrepared(sessionID, text, "")
}
func (b *chatTaskBridge) publishPrepared(sessionID, text, stamp string) (string, bool) {
	if b == nil || b.pub == nil {
		return "", false
	}
	dedup := sessionchat.ChatTaskDedupKey(sessionID, text)
	note := chatTaskPayload(text)
	if stamp != "" {
		note = strings.Replace(note, "\n", " preflight="+stamp+"\n", 1)
	}
	ev, err := b.pub.PublishAs(eventpub.Request{
		Type:      sessionchat.ChatTaskEventType,
		Involved:  sessionchat.ChatTaskInvolved(sessionID),
		DedupKey:  dedup,
		Scope:     "global",
		Note:      note,
		SessionID: sessionID,
	}, sessionchat.ChatTaskSource)
	if err != nil {
		if b.logf != nil {
			b.logf("cored: chat 任务直达发布失败 session=%s: %v（通道关断形态——chat 侧回执如实）", sessionID, err)
		}
		return "", false
	}
	return ev.ID, true
}

func chatTaskPayload(text string) string {
	body := workflow.RedactSecrets(strings.TrimSpace(text))
	return sessionchat.ChatTaskNote(sessionchat.ChatTaskRouteRecord{Title: firstLineOf(body)}, body) + "\n" + body
}

// Verify the current Scheme at submission time, including after a hot reload.
// Publishing alone does not prove that the hub accepted a workflow run.
func (b *chatTaskBridge) SubmitChatTask(ctx context.Context, sessionID, text string) (sessionchat.TaskReceipt, error) {
	return b.CheckedChatTask(ctx, sessionID, "", text, false)
}
func (b *chatTaskBridge) CheckedChatTask(ctx context.Context, sessionID, scope, text string, dry bool) (sessionchat.TaskReceipt, error) {
	var empty sessionchat.TaskReceipt
	if b == nil || b.pub == nil || b.sch == nil || b.runs == nil {
		return empty, errors.New("任务发布服务未启用")
	}
	if len(text) > 12<<10 {
		return empty, errors.New("任务内容超过 12 KiB，请精简后提交")
	}
	if _, err := b.sch.LookupEventType(sessionchat.ChatTaskEventType); err != nil {
		return empty, errors.New("任务未派发，当前 Scheme 缺少 ChatTaskSubmitted 事件")
	}
	var target string
	for _, rule := range b.sch.DispatchRules() {
		if rule.On == sessionchat.ChatTaskEventType && rule.For == "any" {
			target, _ = strings.CutPrefix(rule.Dispatch, "workflows/")
			if target == rule.Dispatch {
				target = ""
			}
			break
		}
	}
	if target == "" || !b.sch.WorkflowInstalled(target, false) {
		return empty, errors.New("ChatTaskSubmitted 缺少已安装的工作流路由")
	}
	involved, key := sessionchat.ChatTaskInvolved(sessionID), sessionchat.ChatTaskDedupKey(sessionID, text)
	lookup := func() sessionchat.TaskReceipt {
		id, name, event := b.runs.ChatTaskRun(involved, key)
		return sessionchat.TaskReceipt{EventID: event, Workflow: name, Run: id}
	}
	if prev := lookup(); !dry && prev.Run != 0 {
		return prev, nil
	}
	var stamp, summary string
	if b.check != nil {
		var err error
		stamp, summary, err = b.check(ctx, target, scope, sessionID, text)
		if err != nil {
			return sessionchat.TaskReceipt{Workflow: target, DryRun: dry, Blocked: true, Preflight: err.Error()}, nil
		}
	} else {
		return empty, errors.New("任务入口未配置预检")
	}
	if dry {
		return sessionchat.TaskReceipt{Workflow: target, DryRun: true, Preflight: summary}, nil
	}
	id, ok := b.publishPrepared(sessionID, text, stamp)
	if !ok {
		return empty, errors.New("ChatTaskSubmitted 发布失败，请核对事件总线")
	}
	timeout, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		if got := lookup(); got.Run != 0 {
			got.Preflight = summary
			return got, nil
		}
		select {
		case <-timeout.Done():
			return sessionchat.TaskReceipt{EventID: id, Preflight: summary}, nil
		case <-tick.C:
		}
	}
}

// PublishBugReport sessionchat.BugReportPublisher 实现：chat 缺陷反馈句式发布 BugReport 事件
// （source=agent 进程内可信发布；cored-bug-report 声明 triggers.events.types 含 BugReport，
// 经 ImplicitDispatchRules 受理，末节点 nodeExecute op=issue 提交 GitHub issue）。
func (b *chatTaskBridge) PublishBugReport(sessionID, text string) (string, bool) {
	if b == nil || b.pub == nil || b.sch == nil {
		return "", false
	}
	if _, err := b.sch.LookupEventType("BugReport"); err != nil {
		if b.logf != nil {
			b.logf("cored: chat 缺陷反馈通道=off（BugReport 未注册——scheme eventTypes 缺行）")
		}
		return "", false
	}
	dedup := "bug:" + sessionID + ":" + sessionchat.ChatTaskDedupKey(sessionID, text)
	ev, err := b.pub.PublishAs(eventpub.Request{
		Type:      "BugReport",
		Involved:  sessionchat.ChatTaskInvolved(sessionID),
		DedupKey:  dedup,
		Scope:     "global",
		Note:      text,
		SessionID: sessionID,
	}, eventpub.SourceAgent)
	if err != nil {
		if b.logf != nil {
			b.logf("cored: chat 缺陷反馈发布失败 session=%s: %v", sessionID, err)
		}
		return "", false
	}
	return ev.ID, true
}

// firstLineOf 首行截断（本地小函数——不引 sessionchat 内部 clip，桥面只依赖导出面）。
func firstLineOf(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			s = s[:i]
			break
		}
	}
	r := []rune(s)
	if len(r) > 24 {
		return string(r[:24])
	}
	return s
}

// 编译期断言：桥满足 sessionchat.ChatTaskPublisher。
var _ sessionchat.ChatTaskPublisher = (*chatTaskBridge)(nil)
