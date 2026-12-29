// ChatTaskSubmitted 只交给 simple-task。事件路由、派发表和任务模式必须一致。
// 只有任务句式才发布。Session/cored/<id> 用于来源追溯，note 携意图和本次上下文。
package sessionchat

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// ChatTaskEventType chat 直达触发事件形态（scheme eventTypes 注册名同源，
// 零新类型口径——未注册=发布面拒绝，装配锚可见）。
const ChatTaskEventType = schemelib.EventTypeChatTaskSubmitted

// ChatTaskSource 服务侧判定形态（PublishAs source=system——引擎内部源，非 human 注入）。
const ChatTaskSource = "system"

// ChatTaskSessionScopePrefix involved 会话锚前缀（与 sessionliveness.SessionScope 同形态：
// Session/cored/<id>——下游 run 留痕、chat 下游锚读面同源）。
const ChatTaskSessionScopePrefix = "Session/cored/"

// taskWords 任务提交句式形态（submit-task 模式的 chat 侧判据——中英混排；与 intake
// modeCorrectionWords[IntakeModeSubmitTask] 同族词表单点扩展，避免第二份手抄漂移）。
var taskWords = []string{"创建这个任务", "提交这个任务", "执行这个任务", "提个任务", "提交任务", "建个任务", "帮我提", "开个任务", "帮我做个", "执行任务", "跑个任务"}

// bugWords 缺陷反馈句式形态（2026-12-17 用户裁定「chat 可以触发提交 bug」——命中即
// BugReport 事件直达 cored-bug-report：judge 判定→GitHub issue 提交；优先于任务句式判定）。
var bugWords = []string{"提交bug", "提个bug", "报个bug", "反馈bug", "提交 bug", "提个 bug", "报个 bug",
	"反馈 bug", "报个问题", "提个缺陷", "反馈缺陷", "report a bug", "submit a bug"}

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
//   - 命中任务形态表=任务；
//   - 显式纠正形态（「这就是聊天」族——#407 modeCorrectionWords 复用）优先降级为聊天；
//   - 确认形态（#423 确认写入通路）与创建句式（#422 workflow-creation）不抢——对象通路
//     已在 objectTurn 拦截面先行消费，本判定只管「直接执行的任务」。
//
// 纯函数直测；判错可一句话纠正（纠正形态优先级最高——判错不丢单口径同族）。
func IsTaskSubmission(msg string) bool {
	return explicitTaskSubmission(msg) || !IsBugReportSubmission(msg) && changeAssignment(msg)
}

// Attachment forwarding requires an explicit command, never an inferred change.
func explicitTaskSubmission(msg string) bool {
	m := strings.ToLower(strings.TrimSpace(msg))
	if m == "" || discussionOnly(m) {
		return false
	}
	if IsBugReportSubmission(m) {
		return false // bug 反馈句式走 BugReport 通路（IsBugReportSubmission 单点），不进普通任务
	}
	command := commandText(m)
	if strings.HasSuffix(command, "吗") || strings.HasSuffix(command, "么") || strings.HasPrefix(command, "创建这个任务的") {
		return false
	}
	// Only accept a distinct publish command. Discussions such as
	// “发布任务都自动执行” describe policy and must not start a job.
	if command == "发布这个任务" {
		return true
	}
	for _, prefix := range []string{"发布任务", "发布这个任务"} {
		if rest, ok := strings.CutPrefix(command, prefix); ok && strings.TrimLeft(rest, " ，,：:\t\n") != rest {
			goal := strings.TrimLeft(rest, " ，,：:\t\n")
			return goal != "" && !strings.HasPrefix(goal, "为什么") && !strings.HasPrefix(goal, "如何") && !strings.HasPrefix(goal, "怎么")
		}
	}
	return commandStartsWith(m, taskWords) || shortTaskCommand(taskCommandText(m)) || researchTask(m)
}

// IsBugReportSubmission 缺陷反馈句式判定（2026-12-17「chat 可以触发提交 bug」）——
// 命中=BugReport 事件直达 cored-bug-report（末节点 nodeExecute op=issue 提交 GitHub issue）。
func IsBugReportSubmission(msg string) bool {
	m := strings.ToLower(strings.TrimSpace(msg))
	if m == "" {
		return false
	}
	if commandStartsWith(m, bugWords) {
		return true
	}
	// 支持“提交任务，报个 bug”，讨论文字中的例子不会自动提交。
	if commandStartsWith(m, taskWords) || shortTaskCommand(taskCommandText(m)) {
		for _, word := range bugWords {
			if strings.Contains(m, word) {
				return true
			}
		}
	}
	return false
}

// chatDirectWords 聊天纠正形态（#407 modeCorrectionWords chat-direct 族——纠正优先级最高；
// 与 intake 侧同表语义，此处只读不扩：扩形态改 intake.modeCorrectionWords 单点）。
var chatDirectWords = []string{"这就是聊天", "纯聊天", "只是聊天", "随便聊聊", "就聊天"}

// ChatTaskDedupKey 事件幂等键（scheme ChatTaskSubmitted 行声明形态 chattask:<session>:<hash8>
// ——同会话同内容重入聚合、实质变更各成一行；hash8=内容 sha256 前 8 位，与 docface
// sessionDocEdgeKey 同代际形态）。
func ChatTaskDedupKey(sessionID, text string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(text)))
	return fmt.Sprintf("chattask:%s:%s", sessionID, hex.EncodeToString(sum[:])[:8])
}

// ChatTaskInvolved 事件 involved 会话锚（Session/cored/<id>——sessionliveness.SessionScope
// 同形态零二次源）。
func ChatTaskInvolved(sessionID string) string {
	return ChatTaskSessionScopePrefix + strings.TrimSpace(sessionID)
}

// ChatTaskRouteRecord #443 路由记录形态（随事件 note 透传——下游 run 卡/briefing 可读：
// 任务类型/标签/目标系统/标题；routeRecord 缺席段留空不编造）。
type ChatTaskRouteRecord struct {
	Type   string `json:"type,omitempty"`   // 任务类型词（如 fix/implement/query——chat agent 判定）
	Tags   string `json:"tags,omitempty"`   // 标签串（逗号分隔——原样透传）
	System string `json:"system,omitempty"` // 目标系统名（缺席=引擎缺省通道）
	Title  string `json:"title,omitempty"`  // 人读标题（缺席=消息首行截断）
}

// ChatTaskNote 事件 note 形态（routeRecord 紧凑投影——engine 侧 deriveRunTitle 据此出人读名；
// 键值形态 k=v 空格分隔，缺席段不出键）。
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

// publishChatBugReport 缺陷反馈提交出口（2026-12-17「chat 可以触发提交 bug」通路半边；
// 调用方持 s.mu 锁）。p 缺席/类型未注册=通道关断（返回 false，调用方回执「bug 反馈通路
// 未接线」诚实形态）。事件=BugReport（scheme eventTypes 已注册，dispatch=cored-bug-report
// ——工作流末节点 nodeExecute op=issue 提交 GitHub issue）；involved=WorkService/global/cored
// （与 FioRuntimeFault 同锚）；note 携用户缺陷描述全文（judge 自由文本）。
func (s *Service) publishChatBugReport(sess *Session, text string) (string, bool) {
	if s.BugReports == nil || sess == nil {
		return "", false
	}
	return s.BugReports.PublishBugReport(sess.ID, text)
}

// BugReportPublisher BugReport 事件发布面（cored 装配=eventpub.Publisher.PublishAs 桥）。
type BugReportPublisher interface {
	// PublishBugReport 发布一条 chat 缺陷反馈事件；返回 (eventId, ok)——ok=false=通道关断。
	PublishBugReport(sessionID, text string) (string, bool)
}

// AttachBugReportPublisher 挂 BugReport 发布面（cored 装配层调用；nil=通道缺席）。
func (s *Service) AttachBugReportPublisher(p BugReportPublisher) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.BugReports = p
}

// --- R17 chat 直触发 workflow（跑个workflow <名>）——chatmode 直接触发通路 ---

// ChatWorkflowRunner 点名触发一条 workflow run 的面（manual 同源：cored 装配注入
// RunLog.StartRunOutcome；sessionchat 不感知引擎——经本接口收敛）。
type ChatWorkflowRunner interface {
	// RunWorkflow 点名跑 workflow；返回 (run 号, 受理原因, ok)。ok=false=被闸拒绝（原因如实透传）。
	RunWorkflow(name, reason string) (int64, string, bool)
}

// ChatWorkflowCommand chat 里点名跑 workflow 的命令形态（中英混排；句首前缀命中即拦——
// 确定性触发，不猜意图：用户点名 > 模式判定 > LLM。判错可换说法或「这就是聊天」兜底）。
var chatWorkflowWords = []string{"跑个workflow", "跑个工作流", "执行工作流", "run workflow"}

// ParseChatWorkflowCommand 解析「跑个workflow <名>」命令：命中返回 (workflow 名, ok)。
// 名取首个空白段后的第一段 token；无名=ok=false（回执用法提示，不猜名字）。
func ParseChatWorkflowCommand(msg string) (string, bool) {
	m := strings.TrimSpace(msg)
	low := strings.ToLower(m)
	for _, w := range chatWorkflowWords {
		idx := strings.Index(low, strings.ToLower(w))
		if idx < 0 {
			continue
		}
		rest := strings.TrimSpace(m[idx+len(w):])
		rest = strings.TrimPrefix(rest, "：")
		rest = strings.TrimPrefix(rest, ":")
		rest = strings.TrimSpace(rest)
		if rest == "" {
			return "", false
		}
		name := strings.Fields(rest)[0]
		return strings.Trim(name, "`\"'"), true
	}
	return "", false
}

// AttachChatWorkflowRunner 挂点名触发面（cored 装配层调用；nil=命令通道缺席——
// chat 侧回执「通道未接线」诚实形态）。
func (s *Service) AttachChatWorkflowRunner(p ChatWorkflowRunner) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ChatWorkflows = p
}

// chatRunReply 点名触发的回执形态（reply 给转录，workflow/run 给事件数据面）。
type chatRunReply struct {
	reply    string
	workflow string
	run      int64
	ok       bool
}

// chatWorkflowCommandLike 形态疑似判定（「跑个workflow」但没带名字——回用法不落 LLM）。
func chatWorkflowCommandLike(msg string) bool {
	if !commandStartsWith(msg, chatWorkflowWords) {
		return false
	}
	name, found := ParseChatWorkflowCommand(msg)
	if !found {
		return true
	}
	// 只接受完整点名命令，带后续问题或说明的自然语言先交给对话处理。
	trimmed := strings.TrimRight(strings.TrimSpace(msg), "`\"'")
	return workflowToken.MatchString(name) && strings.HasSuffix(trimmed, name)
}

// 用户明确点名的命令可以直达。普通讨论、引用和否定句留给 Chat。
func commandText(msg string) string {
	low := strings.ToLower(strings.TrimSpace(msg))
	if readOnlyRequest(low) || strings.HasSuffix(low, "?") || strings.HasSuffix(low, "？") {
		return ""
	}
	for _, word := range chatDirectWords {
		if strings.Contains(low, word) {
			return ""
		}
	}
	for _, prefix := range []string{"请帮我", "帮我", "请", "麻烦", "我想", "please "} {
		if rest, ok := strings.CutPrefix(low, prefix); ok {
			return strings.TrimSpace(rest)
		}
	}
	return low
}

func commandStartsWith(msg string, words []string) bool {
	command := commandText(msg)
	if command == "" {
		return false
	}
	for _, word := range words {
		if strings.HasPrefix(command, word) || strings.HasPrefix(strings.ToLower(strings.TrimSpace(msg)), word) {
			return true
		}
	}
	return false
}
