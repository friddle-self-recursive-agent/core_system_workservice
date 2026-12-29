package sessionchat

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// ChangeRequest is built from the authenticated turn. Tool arguments and
// history may never select a workflow, a different system or a principal.
type ChangeRequest struct {
	Session, System, Text string
	Workflows             []string
}

func (t *messageTurn) needsChangeRoute(now time.Time) bool {
	if changeAssignment(t.text) {
		return true
	}
	if !continuesDiscussion(t.text) || t.policy == nil || !t.policy.Memory.Uses("history") {
		return false
	}
	cutoff := now.Add(-time.Duration(t.policy.Memory.TTLMinutes) * time.Minute).UnixMilli()
	for i := len(t.sess.Events) - 1; i >= 0; i-- {
		e := t.sess.Events[i]
		if e.Time < cutoff || startsNewTask(e) || e.Type == schemelib.ChatEventTypeAssistantTask || e.Type == schemelib.ChatEventTypeAssistantWorkflow {
			break
		}
		if e.Type == schemelib.ChatEventTypeAssistantMessage && e.Data["pendingChange"] == true {
			return true
		}
		if e.Type == schemelib.ChatEventTypeUserMessage {
			// Only consult the nearest request, not older unrelated tasks.
			return changeAssignment(chatEventText(e.Data["content"]))
		}
	}
	return false
}

func (s *Service) submitChange(r *http.Request, t *messageTurn, request string) (TaskReceipt, error) {
	if t.policy != nil && slices.Contains(t.policy.Rules.DeniedTools, ToolWorkflowRun) {
		return TaskReceipt{}, errors.New("当前会话规则禁止启动变更工作流")
	}
	system := t.sess.Scope
	if t.sess.Selection != nil {
		system = t.sess.Selection.System
	}
	hint := systemHint(t.text, "")
	if explicitSystem.MatchString(t.text) && (hint == "" || system != "" && system != "global" && hint != system) {
		return TaskReceipt{}, errors.New("目标系统不明确或与当前会话冲突，请选择一个目标系统")
	}
	if system == "" || system == "global" {
		system = hint
	}
	if system == "" || system == "global" {
		// A leading, exact identifier in the authorized catalog is useful for
		// terse requests. Never select a system by fuzzy similarity or host.
		if words := strings.Fields(t.text); len(words) > 1 {
			id := strings.TrimRight(words[0], "：:，,")
			for _, ref := range t.references.Allowed {
				parts := strings.Split(ref, "/")
				if len(parts) == 3 && parts[0] == schemelib.KindServiceDesc && parts[2] == id {
					system = id
					break
				}
			}
		}
	}
	if system == "" || system == "global" {
		return TaskReceipt{}, errors.New("无法确定目标系统，请在会话中选择对应系统，再说“按刚才说的做”")
	}
	if s.SubmitChange == nil {
		return TaskReceipt{}, errors.New("当前实例没有接入系统变更任务入口")
	}
	return s.SubmitChange(r, ChangeRequest{Session: t.sess.ID, System: system, Text: request, Workflows: t.taskWorkflows})
}

// A failed admission is visible and resumable, but never an assistant/task
// receipt. taskRequest uses an actual receipt as the history boundary.
func (s *Service) pendingChange(w http.ResponseWriter, t *messageTurn, err error) {
	reply := "已识别变更需求，尚未派发。" + strings.TrimSpace(err.Error())
	s.mu.Lock()
	s.recordIntakeLocked(t, schemelib.ChatEventTypeAssistantMessage, map[string]any{
		"pendingChange": true, "provider": "intake", "model": "core-task-channel",
		"content": []map[string]any{{"type": "text", "text": reply}},
	})
	s.save(t.sess)
	seq := t.sess.Seq
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": false, "accepted": false, "channel": channelTask, "seq": seq, "reply": reply, "error": reply})
}
