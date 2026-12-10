// sessionchat451.go —— default-task v2 chat M2 直达通道（issue #451）。
//
// 设计依据：core_system_instance runtime/workflows/default-task-design.md §5（2026-12-10
// 用户令「default-task 就是 chat 简单对话后直接执行任务……至少审批是避免了」）。
//
// 通路：chat 会话发任务（R-UX-16 submit-task 模式——#407 RouteMode 判定词形）→
// ChatTaskSubmitted 事件进总线（route=workflows/default-task，v2 chat-direct 相位序列
// 无审批闸直达执行；安全兜底=brakes+写面闸+maxRiskLevel——免的是人工放行不是纪律）。
// 事件 involved=Session/cored/<id>（会话锚——下游链进展锚可回查会话转录），note 携
// #443 routeRecord（type/tags/system/标题）。
//
// 口径红线（R-ENG-3 单点收口）：
//   - 词形判定与事件发布只在 sessionchat 一处；引擎侧不 chat 词形二次判——只消费已注册
//     事件（route 归 workflow/default-task，触发面既有表驱动零改动）；
//   - 发布走 publisher 的 PublishAs（source=core——服务侧判定的审计事实，非 human 注入）；
//   - 发布器/事件类型缺席=通道关断（回执如实词形可见，不假装已派单——诚实投影）；
//   - 纯聊天零翻转：判定未命中（非任务句式）照旧调 LLM 回话。
package sessionchat

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// ChatTaskEventType default-task v2 chat 直达触发事件词形（scheme eventTypes 注册名同源，
// 零新类型口径——未注册=发布面拒绝，装配锚可见）。
const ChatTaskEventType = "ChatTaskSubmitted"

// ChatTaskSource 服务侧判定词形（PublishAs source=core——引擎内部源，非 human 注入）。
const ChatTaskSource = "core"

// ChatTaskSessionScopePrefix involved 会话锚前缀（与 sessionliveness.SessionScope 同词形：
// Session/cored/<id>——下游 run 留痕、chat 下游锚读面同源）。
const ChatTaskSessionScopePrefix = "Session/cored/"

// taskWords 任务提交句式词形（submit-task 模式的 chat 侧判据——中英混排；与 intake
// modeCorrectionWords[IntakeModeSubmitTask] 同族词表单点扩展，避免第二份手抄漂移）。
var taskWords = []string{"提个任务", "提交任务", "建个任务", "帮我提", "开个任务", "帮我做个", "执行任务", "跑个任务"}

// ChatTaskPublisher ChatTaskSubmitted 发布面（sessionchat 不感知总线/权限——经注入面收敛；
// 生产装配=eventpub.Publisher.PublishAs，测试=替身）。
type ChatTaskPublisher interface {
	// PublishChatTask 发布一条 chat 任务直达事件；返回 (eventId, ok)——ok=false=通道关断
	// （发布器缺席/类型未注册/总线拒绝），调用方如实回执不装成功。
	PublishChatTask(sessionID, text string) (string, bool)
}

// AttachChatTaskPublisher 挂 ChatTaskSubmitted 发布面（cored 装配层调用；nil=通道缺席）。
func (s *Service) AttachChatTaskPublisher(p ChatTaskPublisher) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ChatTasks = p
}

// IsTaskSubmission 任务提交句式判定（#451 chat M2 单点判据）：
//   - 命中任务词形表=任务；
//   - 显式纠正词形（「这就是聊天」族——#407 modeCorrectionWords 复用）优先降级为聊天；
//   - 确认词形（#423 确认落稿通路）与创建句式（#422 workflow-creation）不抢——对象通路
//     已在 objectTurn 拦截面先行消费，本判定只管「直接执行的任务」。
//
// 纯函数直测；判错可一句话纠正（纠正词形优先级最高——判错不丢单口径同族）。
func IsTaskSubmission(msg string) bool {
	m := strings.ToLower(strings.TrimSpace(msg))
	if m == "" {
		return false
	}
	for _, w := range chatDirectWords {
		if strings.Contains(m, strings.ToLower(w)) {
			return false // 纠正优先：判错一句话纠正（「这就是聊天」=纯聊天）
		}
	}
	for _, w := range taskWords {
		if strings.Contains(m, strings.ToLower(w)) {
			return true
		}
	}
	return false
}

// chatDirectWords 聊天纠正词形（#407 modeCorrectionWords chat-direct 族——纠正优先级最高；
// 与 intake 侧同表语义，此处只读不扩：扩词形改 intake.modeCorrectionWords 单点）。
var chatDirectWords = []string{"这就是聊天", "纯聊天", "只是聊天", "随便聊聊", "就聊天"}

// ChatTaskDedupKey 事件幂等键（scheme ChatTaskSubmitted 行声明词形 chattask:<session>:<hash8>
// ——同会话同内容重入聚合、实质变更各成一行；hash8=内容 sha256 前 8 位，与 docface
// sessionDocEdgeKey 同代际词形）。
func ChatTaskDedupKey(sessionID, text string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(text)))
	return fmt.Sprintf("chattask:%s:%s", sessionID, hex.EncodeToString(sum[:])[:8])
}

// ChatTaskInvolved 事件 involved 会话锚（Session/cored/<id>——sessionliveness.SessionScope
// 同词形零二次源）。
func ChatTaskInvolved(sessionID string) string {
	return ChatTaskSessionScopePrefix + strings.TrimSpace(sessionID)
}

// ChatTaskRouteRecord #443 路由记录词形（随事件 note 透传——下游 run 卡/briefing 可读：
// 任务类型/标签/目标系统/标题；routeRecord 缺席段留空不编造）。
type ChatTaskRouteRecord struct {
	Type   string `json:"type,omitempty"`   // 任务类型词（如 fix/implement/query——chat agent 判定）
	Tags   string `json:"tags,omitempty"`   // 标签串（逗号分隔——原样透传）
	System string `json:"system,omitempty"` // 目标系统名（缺席=引擎缺省通道）
	Title  string `json:"title,omitempty"`  // 人读标题（缺席=消息首行截断）
}

// ChatTaskNote 事件 note 词形（routeRecord 紧凑投影——engine 侧 deriveRunTitle 据此出人读名；
// 键值词形 k=v 空格分隔，缺席段不出键）。
func ChatTaskNote(rec ChatTaskRouteRecord, text string) string {
	parts := []string{"routeRecord:"}
	if rec.Type != "" {
		parts = append(parts, "type="+rec.Type)
	}
	if rec.Tags != "" {
		parts = append(parts, "tags="+rec.Tags)
	}
	if rec.System != "" {
		parts = append(parts, "system="+rec.System)
	}
	title := rec.Title
	if title == "" {
		title = firstLineClip(text, 24)
	}
	if title != "" {
		parts = append(parts, "title="+title)
	}
	return strings.Join(parts, " ")
}

// firstLineClip 首行截断（与 sessionchat clip 同族——clip 是全文截，此处取首行人读标题）。
func firstLineClip(s string, n int) string {
	s = strings.TrimSpace(strings.SplitN(strings.TrimSpace(s), "\n", 2)[0])
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// publishChatTask 会话任务提交出口（sessionchat451 通路半边；调用方持 s.mu 锁——
// appendEvent 与 save 同拍）。p 缺席=通道关断（返回 false，调用方回执「任务通路未接线」
// 诚实词形，不调 LLM 假装承接）。
func (s *Service) publishChatTask(sess *Session, text string) (string, bool) {
	if s.ChatTasks == nil || sess == nil {
		return "", false
	}
	return s.ChatTasks.PublishChatTask(sess.ID, text)
}
