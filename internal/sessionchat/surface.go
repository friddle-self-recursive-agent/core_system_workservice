package sessionchat

import (
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// AppendSurfaceCard records a clickable Surface card in a chat transcript. The
// card carries only the public surface id/title/summary — never remote targets
// or tickets. Missing session returns false (no fabricated transcript).
func (s *Service) AppendSurfaceCard(sessionID string, card map[string]any) bool {
	id := strings.TrimSpace(sessionID)
	if s == nil || id == "" {
		return false
	}
	cleaned := sanitizeCards([]any{card})
	if len(cleaned) == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.sessions()[id]
	if sess == nil {
		return false
	}
	payload := map[string]any{
		"cards":    cleaned,
		"source":   "surface",
		"model":    "surface-channel",
		"provider": "core",
		"content":  []map[string]any{{"type": "text", "text": ""}},
	}
	s.appendEvent(sess, schemelib.ChatEventTypeAssistantObject, payload)
	s.save(sess)
	return true
}
