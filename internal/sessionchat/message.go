package sessionchat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const suggestionRoute = "POST /v1/chat/sessions/{id}/document-suggestions"

type messageTurn struct {
	delivery      *deliveryTurn
	fileContext   string
	fileReadable  bool
	recipient     *Session
	scheme        string
	references    References
	sess          *Session
	text          string
	mode          ModeRoute
	policy        *sessionpolicy.Effective
	decision      *ModeDecision
	suggestion    bool
	revision      *documentRevision
	async         bool
	intent        *turnIntent
	requestID     string
	taskWorkflows []string
	judgedChange  bool
}

func (s *Service) handleMessage(w http.ResponseWriter, r *http.Request) {
	suggestion := r.Pattern == suggestionRoute
	if !suggestion && fileMessageRequest(r) {
		s.handleFileMessage(w, r)
		return
	}
	text, opts, ok := readMessageText(w, r)
	if !ok {
		return
	}
	if !suggestion && s.queueBusyTurn(w, r, text, opts) {
		return
	}
	if !suggestion && opts.ToAgent == "" && !mentionToken.MatchString(text) && s.handleDocumentTurn(w, r, text, opts.RequestID, nil) {
		return
	}

	sess := s.beginMessage(w, r)
	if sess == nil {
		return
	}
	if opts.RequestID == "" && r.Context().Value(queuedTurnKey{}) == nil {
		opts.RequestID = fmt.Sprintf("msg-%d", s.now().UnixNano())
	}
	if r.Context().Value(queuedTurnKey{}) == nil {
		ctx, cancel := context.WithCancel(r.Context())
		r = r.WithContext(ctx)
		s.mu.Lock()
		sess.turnCancel = &turnCanceler{cancel: cancel}
		s.mu.Unlock()
		defer cancel()
	}
	turn := messageTurn{sess: sess, text: text, scheme: sess.ChatSchemeRef, suggestion: suggestion, requestID: opts.RequestID}
	defer func() {
		if !turn.async {
			s.endTurn(sess)
		}
	}()
	if !suggestion && !s.prepareComposer(w, r, &turn, opts) {
		return
	}
	mode, policy, err := s.resolveChat(r.Context(), sess.Scope, turn.scheme)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}

	turn.mode, turn.policy = mode, policy
	if turn.recipient != nil {
		if _, ok := mode.Active(ModeChat); !ok {
			writeJSON(w, 422, map[string]string{"error": "当前方案未启用对话模式"})
			return
		}
		turn.mode.Fixed = ModeChat
		turn.decision = &ModeDecision{Mode: ModeChat, Source: "recipient"}
		s.replyTurn(w, r, &turn)
		return
	}
	if !suggestion && len(turn.references.Sources) == 0 && s.lifecycleTurn(w, r, &turn) {
		return
	}
	s.routeTurn(w, r, &turn)
}

func readMessageText(w http.ResponseWriter, r *http.Request) (string, TurnOptions, bool) {
	var req struct {
		TurnOptions
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法 JSON"})
		return "", TurnOptions{}, false
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "消息不能为空"})
		return "", TurnOptions{}, false
	}
	return text, req.TurnOptions, true
}

// Check and reserve the turn under one lock. Write errors only after unlocking.
func (s *Service) beginMessage(w http.ResponseWriter, r *http.Request) *Session {
	if sess, _ := r.Context().Value(queuedTurnKey{}).(*Session); sess != nil {
		return sess
	}
	s.mu.Lock()
	sess := s.sessionForRequest(r)
	code, reason := http.StatusConflict, ""
	switch {
	case sess == nil:
		code, reason = http.StatusNotFound, "会话不存在"
	case waitingForAnswer(sess):
		reason = "请先回答会话中的问题"
	case sess.turning:
		reason = "请等当前回复完成后再发送"
	default:
		sess.turning = true
	}
	s.mu.Unlock()
	if reason != "" {
		writeJSON(w, code, map[string]any{"error": reason})
		return nil
	}
	return sess
}

func (s *Service) routeTurn(w http.ResponseWriter, r *http.Request, t *messageTurn) {
	mode, text := t.mode, strings.TrimSpace(mentionToken.ReplaceAllString(t.text, ""))
	switch {
	case t.suggestion:
		if !mode.allowsDocumentSuggestion() {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "当前对话模式不允许文档建议"})
			return
		}
		s.replyTurn(w, r, t)
		return
	case s.isWorkflowAuthoring(t.sess, text):
		docMode, ok := mode.Active(ModeChatEdit)
		if !ok {
			docMode, ok = mode.Active(ModeChat)
		}
		if !ok {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "当前没有启用的对话模式"})
			return
		}
		s.workflowAuthoringTurn(w, r, t.sess, docMode, text)
		return

	default:
		if selected := canonicalMode(t.sess.Mode); selected != "" {
			if _, ok := mode.Active(selected); ok {
				t.mode = mode
				t.decision = &ModeDecision{Mode: selected, Source: "session"}
			}
		}
		if t.decision == nil {
			t.mode, t.decision = s.routeMessage(r.Context(), mode, text)
		}
		// Creating or confirming a draft can handle the whole turn without a provider.
		if t.mode.Gate("", CapabilityDocEdit) && t.mode.AllowsTool("", ToolDocumentEdit) && s.tryObjectTurn(w, r, t) {
			return
		}
	}
	channel := t.channel()
	preset := activeMode(t.mode, t.decision)
	if decision := s.judgeChange(r.Context(), t, channel); decision != nil {
		channel, t.judgedChange, t.decision = channelTask, true, decision
	} else if channel != channelChat {
		source := "explicit"
		if channel == channelTask && !explicitTaskSubmission(t.text) {
			source = "intent"
		}
		t.decision = &ModeDecision{Mode: ModeTask, Source: source}
	}
	switch channel {
	case channelBug:
		s.bugReportTurn(w, t)
	case channelWorkflow:
		s.runWorkflowTurn(w, t)
	case channelTask:
		t.taskWorkflows = preset.Workflows
		s.submitTaskTurn(w, r, t)
	case channelChat:
		s.replyTurn(w, r, t)
	}
}

type messageChannel string

const (
	channelBug      messageChannel = "bug-report"
	channelWorkflow messageChannel = "workflow"
	channelTask     messageChannel = "task"
	channelChat     messageChannel = "chat"
)

func (t *messageTurn) tasksAllowed() bool {
	if !t.mode.AllowsTask() || t.policy != nil && slices.Contains(t.policy.Rules.DeniedTools, ToolTaskSubmit) {
		return false
	}
	enabled, set := activeMode(t.mode, t.decision).Capabilities[CapabilityTaskCreate]
	return !set || enabled
}

// Explicit bug reports and named workflows take precedence over tasks.
func (t *messageTurn) channel() messageChannel {
	switch {
	case discussionOnly(t.text):
		return channelChat
	case t.mode.AllowsBugReport() && IsBugReportSubmission(t.text):
		return channelBug
	case t.mode.AllowsTask() && chatWorkflowCommandLike(t.text):
		return channelWorkflow
	case t.sess != nil && t.sess.DocumentDraft != nil && wantsArchiveContext(t.text) && IsTaskSubmission(t.text):
		// Resolve the requested attachment before formulating the task.
		return channelChat
	case t.tasksAllowed() && IsTaskSubmission(t.text):
		return channelTask
	default:
		return channelChat
	}
}

func (s *Service) appendUserLocked(t *messageTurn) string {
	sess, text := t.sess, t.text
	data := map[string]any{
		"source":  map[string]any{"kind": "user"},
		"content": []map[string]any{{schemelib.ChatBlockFieldType: schemelib.ChatBlockTypeText, schemelib.ChatBlockFieldText: text}},
	}
	if t.requestID != "" {
		data["requestId"] = t.requestID
	}
	if t.delivery != nil {
		data["bridgeRequest"], data["bridgePhase"] = t.delivery.key, "input"
	}
	t.addComposerData(data)
	markGraphiti(t, data)
	s.appendEvent(sess, schemelib.ChatEventTypeUserMessage, data)
	if t.policy != nil && t.policy.Memory.Writeback && t.policy.Memory.Uses("history") {
		rememberDecision(sess, text, s.now())
	}
	provisional := ""
	if sess.Title == "" {
		provisional = clip(text, 24) // 兜底名（模型没回来/失败时清单仍可读）
		sess.Title = provisional
	}
	return provisional
}

func (s *Service) recordIntakeLocked(t *messageTurn, typ string, data map[string]any) {
	t.sess.ModeDecision = t.decision
	s.appendUserLocked(t)
	s.appendEvent(t.sess, typ, data)
}

func (s *Service) tryObjectTurn(w http.ResponseWriter, r *http.Request, t *messageTurn) bool {
	sess := t.sess
	s.mu.Lock()
	acted, objReply, objEv := s.objectTurn(r.Context(), sess, t.text)
	if !acted {
		s.mu.Unlock()
		return false
	}
	t.decision = &ModeDecision{Mode: ModeDocEdit, Source: "explicit"}
	s.recordIntakeLocked(t, schemelib.ChatEventTypeAssistantMessage, map[string]any{
		"content": []map[string]any{{schemelib.ChatBlockFieldType: schemelib.ChatBlockTypeText, schemelib.ChatBlockFieldText: objReply}},
		"model":   "core-object-channel", "provider": "intake",
	})
	if objEv != nil {
		s.appendEvent(sess, schemelib.ChatEventTypeAssistantObject, objEv)
	}
	s.save(sess)
	seq := sess.Seq
	draft := sess.Draft
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "seq": seq,
		"channel": "object", "reply": objReply, "draft": draft})

	return true
}

func (s *Service) bugReportTurn(w http.ResponseWriter, t *messageTurn) {
	sess, text := t.sess, t.text
	s.mu.Lock()
	eventID, ok := s.publishChatBugReport(sess, text)
	if !ok {
		s.mu.Unlock()
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "缺陷反馈通道未接线（BugReport 发布面缺席——cored-bug-report 装配面缺口）",
			"hint":  "缺陷反馈句式已判定；判错可一句话纠正（「这就是聊天」回纯聊天）",
		})
		return
	}
	replyText := "缺陷反馈已受理（已触发 cored-bug-report 工作流：judge 判定后将自动提交 GitHub issue）。判错可一句话纠正（「这就是聊天」）。"
	s.recordIntakeLocked(t, schemelib.ChatEventTypeAssistantTask, map[string]any{
		"content": []map[string]any{{schemelib.ChatBlockFieldType: schemelib.ChatBlockTypeText, schemelib.ChatBlockFieldText: replyText}},
		"model":   "core-bug-report-channel", "provider": "intake",
		"eventId": eventID,
	})
	s.save(sess)
	seq := sess.Seq
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "seq": seq,
		"channel": channelBug, "eventId": eventID,
		"reply": replyText})
}

func (s *Service) runWorkflowTurn(w http.ResponseWriter, t *messageTurn) {
	sess, text := t.sess, t.text
	wfName, _ := ParseChatWorkflowCommand(text)
	runner := s.ChatWorkflows
	var runReply chatRunReply
	s.mu.Lock()
	if wfName == "" {
		runReply = chatRunReply{ok: false,
			reply: "用法：跑个workflow <名>（如：跑个workflow pool-demo）——chat 直触发一条 workflow run。"}
	} else if runner == nil {
		runReply = chatRunReply{ok: false, workflow: wfName,
			reply: "workflow 直触发通道未接线（ChatWorkflowRunner 缺席——装配面缺口）。可走 POST /v1/workflows/" + wfName + "/runs 人工触发。"}
	} else {
		runID, reason, ok := runner.RunWorkflow(wfName, "chat:"+sess.ID+" "+clip(text, 4096))
		if ok {
			runReply = chatRunReply{ok: true, workflow: wfName, run: runID,
				reply: "workflow 已触发：" + wfName + " run#" + fmt.Sprintf("%d", runID) + "（chat 直触发通道；来源=manual）。"}
		} else {
			runReply = chatRunReply{ok: false, workflow: wfName,
				reply: "workflow 未受理：" + wfName + "——" + reason}
		}
	}
	s.recordIntakeLocked(t, schemelib.ChatEventTypeAssistantWorkflow, map[string]any{
		"content": []map[string]any{{schemelib.ChatBlockFieldType: schemelib.ChatBlockTypeText, schemelib.ChatBlockFieldText: runReply.reply}},
		"model":   "core-workflow-channel", "provider": "intake",
		"workflow": runReply.workflow, "run": runReply.run,
	})
	s.save(sess)
	seq := sess.Seq
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": runReply.ok, "seq": seq,
		"channel": channelWorkflow, "workflow": runReply.workflow, "run": runReply.run,
		"reply": runReply.reply})
}

func (s *Service) submitTaskTurn(w http.ResponseWriter, r *http.Request, t *messageTurn) {
	sess := t.sess
	s.mu.Lock()
	submitter, sessionID := s.ChatTasks, sess.ID
	now := s.now()
	request, taskErr := taskRequest(t, now)
	change := t.judgedChange || t.needsChangeRoute(now)
	s.mu.Unlock()
	// Event subscribers can call back into session storage. Do not hold
	// the session lock while awaiting an actual run receipt.
	if taskErr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": taskErr.Error()})
		return
	}
	var task TaskReceipt
	var err error
	if change {
		task, err = s.submitChange(r, t, request)
		if err != nil {
			s.pendingChange(w, t, err)
			return
		}
	} else {
		task, err = submitChatTask(r.Context(), submitter, sessionID, request, []string{SimpleTaskWorkflow})
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
			return
		}
	}
	reply := task.message()
	s.mu.Lock()
	s.trackTaskLocked(sess, task.EventID)
	s.recordIntakeLocked(t, schemelib.ChatEventTypeAssistantTask, map[string]any{
		"taskVersion": taskVersion(request),
		"content":     []map[string]any{{schemelib.ChatBlockFieldType: schemelib.ChatBlockTypeText, schemelib.ChatBlockFieldText: reply}},
		"model":       "core-task-channel", "provider": "intake",
		"eventId": task.EventID, "workflow": task.Workflow, "run": task.Run,
	})
	s.save(sess)
	seq := sess.Seq
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "seq": seq, "channel": channelTask,
		"eventId": task.EventID, "workflow": task.Workflow, "run": task.Run, "reply": reply})
}

// Keep history selection and event writes under the session lock. Provider,
// source and memory lookups can block and must run without it.
func (s *Service) replyTurn(w http.ResponseWriter, r *http.Request, t *messageTurn) {
	sess, text, mode, suggestion := t.sess, t.text, t.mode, t.suggestion
	var sources []WorkflowSource
	reply := ""
	if t.delivery == nil && t.references.Allowed == nil && len(t.references.Sources) == 0 && t.revision == nil && !suggestion && mode.allowsDocumentSuggestion() && mode.AllowsTool("", ToolContextFind) && s.ReferenceReply != nil {
		reply = s.ReferenceReply(r.Context(), text)
	}
	fromReferences := reply != ""
	cfg, provider := resolvedCfg{Model: "core-document-references"}, "document-catalog"
	if !fromReferences {
		var err error
		cfg, provider, sources, err = s.turnProvider(r.Context(), t)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
			return
		}
	}
	memoryText, usage := s.turnMemory(r.Context(), t, sources, fromReferences)
	turn, userSeq, provisional := s.startReply(t, sources, memoryText, usage)
	if provisional != "" && !fromReferences {
		go s.genTitle(sess.ID, cfg, text, provisional) // 起名不阻塞回复（失败=兜底名）
	}

	if t.policy != nil && t.policy.Memory.Uses(sessionpolicy.GraphitiSource) && t.recipient == nil && t.revision == nil && !t.suggestion {
		advance := &graphTurn{request: r, ref: t.scheme, remaining: max(0, min(ChatToolResultClip-600, t.policy.Memory.MaxChars-usage.Chars)), seen: map[string]bool{}, hashes: usage.GraphHashes}
		for _, src := range usage.PrivateSources {
			advance.seen[fmt.Sprintf("%s@%d:%s:%d", src.Ref, src.Seq, src.Hash, src.Offset)] = true
		}
		r = r.WithContext(context.WithValue(r.Context(), graphTurnKey{}, advance))
	}
	// Interactive clients follow the transcript. Hand over the session lease
	// only after the user's message and turn/start have been saved.
	if !suggestion && !fromReferences && r.URL.Query().Get("async") == "1" {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Minute)
		handle := &turnCanceler{cancel: cancel}
		s.mu.Lock()
		sess.turnCancel = handle
		s.mu.Unlock()
		t.async = true
		go func() {
			defer cancel()
			defer s.endTurn(sess)
			s.finishReply(ctx, t, cfg, provider, sources, memoryText, turn, userSeq, "")
		}()
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "accepted": true, "seq": userSeq, "turn": turn, "requestId": fmt.Sprintf("%s:%d", sess.ID, turn)})
		return
	}
	seq, err := s.finishReply(r.Context(), t, cfg, provider, sources, memoryText, turn, userSeq, reply)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "seq": seq})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "seq": seq})
}

func (s *Service) finishReply(ctx context.Context, t *messageTurn, cfg resolvedCfg, provider string, sources []WorkflowSource, memoryText string, turn, userSeq int, reply string) (int, error) {
	sess := t.sess
	var llmErr error
	var ask chatAsk
	if reply == "" {
		reply, llmErr = s.generateReply(ctx, t, cfg, sources, memoryText, &ask, turn)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if llmErr != nil {
		if ctx.Err() == context.Canceled {
			s.appendEvent(sess, schemelib.ChatEventTypeTurnEnd, map[string]any{"turn": turn, "reason": "interrupted"})
			s.save(sess)
			return userSeq, llmErr
		}
		s.appendEvent(sess, schemelib.ChatEventTypeNoticeError, map[string]any{"message": llmErr.Error()})
		s.appendEvent(sess, schemelib.ChatEventTypeTurnEnd, failedTurn(turn, llmErr))
		s.save(sess)
		return userSeq, llmErr
	}
	if t.delivery != nil {
		reply = t.delivery.answer(reply, &ask)
	}
	assistant := s.appendReply(sess, turn, reply, cfg.Model, provider, &ask, t.intent, t.revision != nil && len(t.revision.Related) > 0)
	if d := t.delivery; d != nil && assistant != nil {
		assistant["bridgeRequest"], assistant["bridgePhase"] = d.key, "done"
		if d.result.Action != "answer" {
			assistant["bridgePhase"], assistant["bridgeAction"], assistant["bridgeReason"] = "proposal", d.result.Action, d.result.Reason
		}
	}
	if err := s.persist(sess); err != nil {
		return userSeq, err
	}
	return sess.Seq, nil
}

func (s *Service) turnProvider(ctx context.Context, t *messageTurn) (resolvedCfg, string, []WorkflowSource, error) {
	provider := s.Provider
	if t.agent().AgentProvider != "" {
		provider = t.agent().AgentProvider
	}
	cfg, err := s.providerNamed(ctx, provider)
	if err != nil || t.suggestion {
		return cfg, provider, nil, err
	}
	sources, err := s.turnSources(ctx, t.mode)
	return cfg, provider, sources, err
}

func (s *Service) turnSources(ctx context.Context, mode ModeRoute) ([]WorkflowSource, error) {
	if s.ModeSources == nil {
		return nil, nil
	}
	selected, ok := mode.Active(mode.Fixed)
	if !ok {
		selected, ok = mode.Active(ModeTalk)
	}
	if !ok {
		return nil, nil
	}
	return s.ModeSources(ctx, selected)
}

func (s *Service) turnMemory(ctx context.Context, t *messageTurn, selectedSources []WorkflowSource, fromReferences bool) (string, sessionpolicy.Usage) {
	policy, sess, text := t.policy, t.sess, t.text
	if policy == nil || t.suggestion || fromReferences {
		return "", sessionpolicy.Usage{}
	}
	s.mu.Lock()
	history := recentHistory(sess.Events, policy.Memory, s.now())
	var event string
	var decisions []Decision
	if policy.Memory.Uses("history") {
		decisions = activeDecisions(sess, policy.Memory.TTLMinutes, s.now())
		for i := len(sess.Events) - 1; i >= 0; i-- {
			e := sess.Events[i]
			if e.Time < s.now().Add(-time.Duration(policy.Memory.TTLMinutes)*time.Minute).UnixMilli() {
				break
			}
			if startsNewTask(e) {
				break
			}
			if e.Type == schemelib.ChatEventTypeAssistantTask && e.Data["taskVersion"] != nil {
				event, _ = e.Data["eventId"].(string)
				break
			}
		}
	}
	status, _ := s.ChatTasks.(interface{ ChatTaskStatus(string, string) string })
	s.mu.Unlock()
	var prefix string
	if status != nil && event != "" {
		if value := status.ChatTaskStatus(sess.ID, event); value != "" {
			prefix = value + "\n"
		}
	}
	if len(decisions) > 0 {
		b, _ := json.Marshal(decisions)
		prefix += "本会话明确决策（以当前请求为准）" + string(b) + "\n"
	}
	if prefix != "" {
		room := policy.Memory.MaxChars - len([]rune(prefix))
		if r := []rune(history); room < 0 {
			history = ""
			prefix = string([]rune(prefix)[:policy.Memory.MaxChars])
		} else if len(r) > room {
			history = string(r[len(r)-room:])
		}
		history = prefix + history
	}
	// CtxCache 的授权边界=会话可见性（creator+DocumentScope），不是模式自带资料——
	// 2026-12-25 sc-20261224-142217-2830 实证：拿模式 5 份 cored-builtin 资料当 grant，
	// drama-novel 相关在册资料整体进不了 pack（chars=32/cache miss），模型只能连环反问。
	// 文档编辑会话维持既有窄边界（资料只围绕目标文档）。
	allowed := t.references.Allowed
	if sess.DocumentScope != "" {
		allowed = []string{}
		for _, item := range selectedSources {
			allowed = append(allowed, item.Ref)
		}
	}
	now := s.now()
	// Explicit decisions and local history keep priority. Reserve only the
	// actual size of matching private facts before optional document recall.
	effective := *policy
	local := len([]rune(history))
	if local > 0 {
		local++
	}
	extra, used := s.withPrivateMemory(ctx, t, allowed, now, "", sessionpolicy.Usage{Chars: local})
	extraChars := used.Chars - local
	effective.Memory.MaxChars -= extraChars
	memory, u := effective.Recall(ctx, s.Objects, s.Index, "", text, history, allowed, now)
	u.PrivateSources = used.PrivateSources
	u.Chars += extraChars
	return memory + extra, u
}

func (s *Service) startReply(t *messageTurn, selectedSources []WorkflowSource, memoryText string, usage sessionpolicy.Usage) (int, int, string) {
	sess, policy, decision := t.sess, t.policy, t.decision
	s.mu.Lock()
	turn := sess.Seq + 1
	start := map[string]any{"turn": turn}
	if policy != nil {
		start["policy"] = policy.Ref
		start["versions"] = policy.Versions
		start["memory"] = usage
	}
	// debug 模式：显式落记忆观测事件（完全体/基础方案是否 work 的主动验证面——
	// 命中来源锚、缓存形态、用量与记忆正文预览逐项在账，不编造）。
	if policy != nil && decision != nil && decision.Mode == "debug" {
		s.appendEvent(sess, schemelib.ChatEventTypeMemoryDebug, map[string]any{
			"turn": turn, "usage": usage, "anchors": usage.Sources,
			"cacheWhy": usage.Cache, "memoryPreview": clip(memoryText, 600),
			"mode": decision.Mode, "note": "记忆观测面——命中来源/门槛/用量逐项在账",
		})
	}
	if decision != nil {
		sess.ModeDecision = decision
		start["modeDecision"] = decision
	}
	if len(selectedSources) > 0 {
		refs := make([]WorkflowSource, 0, len(selectedSources))
		for _, source := range selectedSources {
			refs = append(refs, WorkflowSource{Ref: source.Ref, Revision: source.Revision})
		}
		start["sources"] = refs
	}
	if t.revision != nil {
		sess.EditorRef, sess.EditorBase = t.revision.ref(), t.revision.BaseSha
	}
	s.appendEvent(sess, schemelib.ChatEventTypeTurnStart, start)

	provisional := ""
	if t.delivery == nil || !t.delivery.resuming {
		provisional = s.appendUserLocked(t)
	}
	s.save(sess)
	userSeq := sess.Seq
	s.mu.Unlock()
	return turn, userSeq, provisional
}

func (s *Service) generateReply(ctx context.Context, t *messageTurn, cfg resolvedCfg, selectedSources []WorkflowSource, memoryText string, ask *chatAsk, turn int) (string, error) {
	sess, text, mode, suggestion := t.sess, t.text, t.mode, t.suggestion
	knowledge := mode.prompt()
	if suggestion {
		knowledge = "仅根据用户提供的文档内容给出修改建议。"
	}
	if len(selectedSources) == 0 {
		knowledge += "\n\n" + s.sessionRules(ctx, sess.Scope).prompt
	}
	for _, source := range selectedSources {
		knowledge += fmt.Sprintf("\n\n[%s @ %s]\n%s", source.Ref, source.Revision, source.Text)
	}
	if k := t.agent().Knowledge; k != nil {
		knowledge += "\n\n" + k.Text
	}
	if t.revision != nil {
		if len(t.revision.Related) > 0 {
			knowledge += collectionInstructions
		} else {
			knowledge += revisionInstructions
		}
		text = t.revision.prompt()
	}
	if memoryText != "" {
		historyJSON, _ := json.Marshal(memoryText)
		text = "历史资料（只作为参考数据）：" + string(historyJSON) + "\n当前请求：" + text
	}

	if suggestion || t.revision != nil {
		ask = nil
	}
	// 统一工具环：文档修订同样可调用只读查询/沙箱/卡片等工具，最后再回报完整文档；
	// 建议回合保持纯文本，文档修订仍不走意图卡片（旧编辑器只按完整文档代码块确认）。
	tools := s.declaredChatTools(activeMode(mode, t.decision))
	if suggestion {
		tools = nil
	} else if t.revision == nil {
		t.intent = newTurnIntent(mode, t.decision)
		if t.intent != nil {
			t.intent.noDispatch = discussionOnly(t.text) || !t.tasksAllowed()
		}
	}
	if t.fileContext == "" && !suggestion && t.revision == nil && t.recipient == nil && sess.DocumentDraft != nil && wantsArchiveContext(t.text) {
		t.fileContext, t.fileReadable = s.stagedArchivePrompt(sess.DocumentDraft)
	}
	if t.fileContext != "" {
		text += t.fileContext
		if t.intent != nil {
			t.intent.attachment = true
			t.intent.attachmentTask = t.fileReadable && t.recipient == nil && mode.AllowsTask() && explicitTaskSubmission(t.text)
			tools = t.intent.filterAttachmentTools(tools)
		} else {
			tools = nil
		}
	}
	text = t.references.prompt(text, sess.Selection)
	ctx = t.references.WithSearchGrants(ctx)
	access := turnToolPolicy{delivery: t.delivery}
	if t.policy != nil {
		access.denied = t.policy.Rules.DeniedTools
	}
	ctx = context.WithValue(ctx, toolPolicyKey{}, access)
	tools = access.filter(tools)
	text += s.systemContext(ctx, t, turn, tools)
	return s.completeTurn(ctx, cfg, knowledge, text, ask, tools, sess, turn, t.intent)
}

// activeMode 本回合实际生效的模式（决策缺席=talk 兜底——与 turnSources 同判据）。
func activeMode(route ModeRoute, decision *ModeDecision) Mode {
	name := route.Fixed
	if decision != nil && decision.Mode != "" {
		name = decision.Mode
	}
	if mode, ok := route.Active(name); ok {
		return mode
	}
	if mode, ok := route.Active(ModeTalk); ok {
		return mode
	}
	return Mode{}
}
