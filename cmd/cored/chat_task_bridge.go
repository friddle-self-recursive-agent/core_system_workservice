// Chat 任务先按当前 Scheme 校验，再由事件总线分发并关联运行回执。
package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// chatTaskBridge sessionchat → eventpub 桥（sessionchat.ChatTaskPublisher 实现）。
type chatTaskBridge struct {
	runs *workflow.RunLog
	repo lifecycle.Reader
	pub  *eventpub.Publisher
	sch  *scheme.Scheme
	logf func(string, ...any)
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
	if b == nil || b.pub == nil {
		return "", false
	}
	dedup := sessionchat.ChatTaskDedupKey(sessionID, text)
	ev, err := b.pub.PublishAs(eventpub.Request{
		Type:      sessionchat.ChatTaskEventType,
		Involved:  sessionchat.ChatTaskInvolved(sessionID),
		DedupKey:  dedup,
		Scope:     "global",
		Note:      chatTaskPayload(text),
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

// The first line is the event's title projection. The body is the original
// submission, including the caller's approved discussion context.
func chatRequest(ctx context.Context, repo lifecycle.Reader, note string) (*workflow.RunRequest, error) {
	route, err := sessionpolicy.ResolveOneShot(ctx, repo, "")
	if err != nil {
		return nil, err
	}
	if route.WorkflowRef != sessionchat.SimpleTaskWorkflow {
		return nil, errors.New("普通任务入口与 ChatTaskSubmitted 派发规则不一致，请核对运行规则")
	}
	if strings.HasPrefix(note, "routeRecord:") {
		_, note, _ = strings.Cut(note, "\n")
	}
	note = workflow.RedactSecrets(strings.TrimSpace(note))
	if note == "" || len(note) > 12<<10 {
		return nil, errors.New("普通任务需要有效意图和上下文")
	}
	intent, background, _ := strings.Cut(note, "\n")
	return &workflow.RunRequest{Intent: intent, Context: strings.TrimSpace(background), WorkflowRef: route.WorkflowRef, WorkflowRevision: route.WorkflowRevision, PolicyRef: route.PolicyRef, PolicyRevision: route.PolicyRevision}, nil
}

// Verify the current Scheme at submission time, including after a hot reload.
// Publishing alone does not prove that the hub accepted a workflow run.
func (b *chatTaskBridge) SubmitChatTask(ctx context.Context, sessionID, text string) (sessionchat.TaskReceipt, error) {
	return b.SubmitModeTask(ctx, sessionID, text, []string{sessionchat.SimpleTaskWorkflow})
}

func (b *chatTaskBridge) SubmitModeTask(ctx context.Context, sessionID, text string, allowed []string) (sessionchat.TaskReceipt, error) {
	var empty sessionchat.TaskReceipt
	if b == nil || b.pub == nil || b.sch == nil || b.runs == nil {
		return empty, errors.New("任务发布服务未启用")
	}
	if len(text) > 12<<10 {
		return empty, errors.New("任务内容超过 12 KiB，请精简后提交")
	}
	event, err := b.sch.LookupEventType(sessionchat.ChatTaskEventType)
	if err != nil {
		return empty, errors.New("任务未派发，当前 Scheme 缺少 ChatTaskSubmitted 事件")
	}
	var target string
	for _, rule := range b.sch.DispatchRules() {
		if rule.On != sessionchat.ChatTaskEventType {
			continue
		}
		if target != "" || rule.For != "any" || rule.Dispatch != "workflows/simple-task" {
			return empty, errors.New("普通聊天任务需要唯一的 simple-task 派发规则")
		}
		target = "simple-task"
	}
	if target == "" || !b.sch.WorkflowInstalled(target, false) {
		return empty, errors.New("ChatTaskSubmitted 缺少已安装的工作流路由")
	}
	if event.Route != "workflows/"+target || b.sch.WorkflowAliases()[target] != "" {
		return empty, errors.New("普通聊天任务的事件和派发规则必须同时指向 simple-task")
	}
	if !slices.Contains(allowed, "Workflow/global/"+target) {
		return empty, errors.New("当前任务模式未授权目标工作流")
	}
	involved, key := sessionchat.ChatTaskInvolved(sessionID), sessionchat.ChatTaskDedupKey(sessionID, text)
	lookup := func() sessionchat.TaskReceipt {
		id, name, event := b.runs.ChatTaskRun(involved, key)
		return sessionchat.TaskReceipt{EventID: event, Workflow: name, Run: id}
	}
	if prev := lookup(); prev.Run != 0 {
		return prev, nil
	}
	if _, err := chatRequest(ctx, b.repo, chatTaskPayload(text)); err != nil {
		return empty, err
	}
	id, ok := b.PublishChatTask(sessionID, text)
	if !ok {
		return empty, errors.New("ChatTaskSubmitted 发布失败，请核对事件总线")
	}
	timeout, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		if got := lookup(); got.Run != 0 {
			return got, nil
		}
		select {
		case <-timeout.Done():
			return sessionchat.TaskReceipt{EventID: id}, nil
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
	if _, err := b.sch.LookupEventType(schemelib.EventTypeBugReport); err != nil {
		if b.logf != nil {
			b.logf("cored: chat 缺陷反馈通道=off（BugReport 未注册——scheme eventTypes 缺行）")
		}
		return "", false
	}
	dedup := "bug:" + sessionID + ":" + sessionchat.ChatTaskDedupKey(sessionID, text)
	ev, err := b.pub.PublishAs(eventpub.Request{
		Type:      schemelib.EventTypeBugReport,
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

// Reconcile even a delayed receipt without trusting a run number in user text.
func (b *chatTaskBridge) ChatTaskStatus(session, event string) string {
	if b == nil || b.runs == nil || event == "" {
		return ""
	}
	for _, r := range b.runs.State().Runs {
		if r.EventID == event && r.ParentRun == 0 && r.Type == sessionchat.ChatTaskEventType && r.Involved == sessionchat.ChatTaskInvolved(session) {
			return fmt.Sprintf("关联运行 #%d · %s · %s/%s · 产物记录 %d", r.Run, r.Workflow, r.Status, r.Phase, len(r.NodeArtifacts))
		}
	}
	return ""
}

func chatTaskNotifications(runs *workflow.RunLog) sessionchat.TaskLookup {
	return func(pending map[string]string) []sessionchat.TaskNotice {
		var out []sessionchat.TaskNotice
		for _, r := range runs.ChatTaskUpdates(pending) {
			sid := pending[r.EventID]
			if sid == "" || sessionchat.ChatTaskInvolved(sid) != r.Involved {
				continue
			}
			out = append(out, sessionchat.TaskNotice{Session: sid, EventID: r.EventID, Run: r.Run, Workflow: r.Workflow, Status: r.Status})
		}
		return out
	}
}
