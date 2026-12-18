package sessionchat

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// A read-only turn has no route to the task publisher, even for malformed
// requests or when the rest of the message quotes a mutating command.
var acceptanceCommand = regexp.MustCompile(`^(?:验收任务|/accept)(?:[[:space:]]|#|$)`)
var acceptanceRun = regexp.MustCompile(`^(?:验收任务|/accept)[ \t]*#?([1-9][0-9]*)[ \t]*$`)

type taskAuditor interface {
	CheckAcceptance(context.Context, string, string, int64) (string, bool)
}

func (s *Service) acceptanceTurn(w http.ResponseWriter, r *http.Request, session *Session, text, id string) {
	line, _, _ := strings.Cut(text, "\n")
	parts := acceptanceRun.FindStringSubmatch(strings.TrimSpace(line))
	var run int64
	if len(parts) == 2 {
		run, _ = strconv.ParseInt(parts[1], 10, 64)
	}
	reply, passed := "请用「验收任务 #运行号」，核验范围为该运行的系统交付。", false
	if run > 0 {
		s.mu.Lock()
		verifier, ok := s.ChatTasks.(taskAuditor)
		s.mu.Unlock()
		reply = "未配置只读验收，无法确认交付。"
		if ok {
			reply, passed = verifier.CheckAcceptance(r.Context(), session.ID, session.Scope, run)
		}
	}
	s.mu.Lock()
	session.ModeDecision = &ModeDecision{Mode: ModeTask, Source: "explicit"}
	s.appendEvent(session, "user/message", map[string]any{"requestId": id, "source": map[string]any{"kind": "user"}, "content": []map[string]any{{"type": "text", "text": text}}})
	s.appendEvent(session, "assistant/message", map[string]any{"model": "core-task-acceptance", "provider": "intake", "content": []map[string]any{{"type": "text", "text": reply}}, "accepted": passed, "checkedRun": run})
	s.save(session)
	seq := session.Seq
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "channel": "acceptance", "seq": seq, "accepted": passed, "checkedRun": run, "reply": reply})
}
