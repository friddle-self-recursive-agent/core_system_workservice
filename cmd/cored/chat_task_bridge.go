// chat_task_bridge.go —— default-task v2 chat M2 直达桥（issue #451，cored 装配层）。
//
// 链路（ghwatch/watchsrc 装配范式同族——事件进总线同一条主干零旁路）：
//
//	① chat 会话任务句式（sessionchat.IsTaskSubmission——R-UX-16 submit-task 判据）→
//	   sessionchat.Service.ChatTasks（本桥 PublishChatTask）；
//	② 本桥经 eventpub.Publisher.PublishAs（source=core 服务侧判定——审计事实非 human
//	   注入）发布 ChatTaskSubmitted：involved=Session/cored/<id>（会话锚——下游链进展锚
//	   回查会话转录）、dedupKey=chattask:<session>:<hash8>（scheme 行同源）、note 携
//	   #443 routeRecord（type/tags/system/标题）；
//	③ 总线 route=workflows/default-task（scheme dispatch ChatTaskSubmitted 行）→ 触发骨架
//	   既有表驱动受理 → default-task v2 chat-direct 相位序列（无审批闸；安全兜底=
//	   brakes+写面闸+maxRiskLevel——免的是人工放行不是纪律）。
//
// 关断纪律（规则 10 保险丝）：publisher 缺席（--allow-apply 未开）/ scheme 未注册
// ChatTaskSubmitted ——任一即 PublishChatTask 返回 false，chat 侧回执「通道未接线」诚实
// 词形（缺口可见，不假装派单）；装配锚 stderr 一条可见。
package main

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
)

// chatTaskBridge sessionchat → eventpub 桥（sessionchat.ChatTaskPublisher 实现）。
type chatTaskBridge struct {
	pub  *eventpub.Publisher
	sch  *scheme.Scheme
	logf func(string, ...any)
}

// newChatTaskBridge 构建桥（pub/sch 任一缺席=nil——通道关断，装配锚可见）。
func newChatTaskBridge(pub *eventpub.Publisher, sch *scheme.Scheme, logf func(string, ...any)) *chatTaskBridge {
	if pub == nil || sch == nil {
		if logf != nil {
			logf("cored: chat 任务直达通道=off（publisher/scheme 缺席——任务句式回执「通道未接线」诚实词形）")
		}
		return nil
	}
	if _, err := sch.LookupEventType(sessionchat.ChatTaskEventType); err != nil {
		if logf != nil {
			logf("cored: chat 任务直达通道=off（%s 未注册——scheme eventTypes 缺行）", sessionchat.ChatTaskEventType)
		}
		return nil
	}
	if logf != nil {
		logf("cored: chat 任务直达通道=on（%s → workflows/default-task chat-direct 序列；无审批闸，安全兜底=brakes+写面闸）", sessionchat.ChatTaskEventType)
	}
	return &chatTaskBridge{pub: pub, sch: sch, logf: logf}
}

// PublishChatTask sessionchat.ChatTaskPublisher 实现：发布一条 chat 任务直达事件。
// ok=false=关断词形（publisher/类型缺席/总线拒绝——调用方如实回执，不降级纯聊天）。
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
		Note:      sessionchat.ChatTaskNote(sessionchat.ChatTaskRouteRecord{Title: firstLineOf(text)}, text),
		SessionID: sessionID,
	}, sessionchat.ChatTaskSource)
	if err != nil {
		if b.logf != nil {
			b.logf("cored: chat 任务直达发布失败 session=%s: %v（通道关断词形——chat 侧回执如实）", sessionID, err)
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
