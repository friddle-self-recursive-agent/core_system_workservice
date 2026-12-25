package sessionchat

import (
	"errors"
	"maps"
	"net/http"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func (r ModeRoute) allowsDocumentEdit() bool {
	return r.Gate(ModeDocEdit, CapabilityDocEdit) && r.AllowsTool(ModeDocEdit, ToolDocumentEdit)
}

// CheckDocumentPreview checks the source of an editable draft. The user can
// revise the Markdown, but a retrieved document or ordinary message must never
// become a draft. Re-resolve the current policy even for historical previews.
func (s *Service) CheckDocumentPreview(r *http.Request, id string, seq int) error {
	s.mu.Lock()
	sess := s.sessions()[id]
	if seq <= 0 || !sessionVisible(r, sess) || !hasDocumentPreview(sess.Events, seq) {
		s.mu.Unlock()
		return errors.New("找不到可编辑的会话草稿")
	}
	scope, ref := sess.Scope, sess.ChatSchemeRef
	s.mu.Unlock()
	route, _, err := s.resolveChat(r.Context(), scope, ref)
	if err != nil {
		return err
	}
	if !route.allowsDocumentEdit() {
		return errors.New("当前会话未启用文档编辑")
	}
	return nil
}

func hasDocumentPreview(events []Event, seq int) bool {
	for _, e := range events {
		if e.Seq != seq || e.Type != schemelib.ChatEventTypeAssistantMessage || leakedReply(e) {
			continue
		}
		// present_document uses map[string]string, restored events use map[string]any.
		switch d := e.Data["documentPreview"].(type) {
		case map[string]string:
			return d["repo"] == "" && d["path"] == "" && strings.TrimSpace(d["content"]) != ""
		case map[string]any:
			content, _ := d["content"].(string)
			return d["repo"] == nil && d["path"] == nil && strings.TrimSpace(content) != ""
		}
	}
	return false
}

// 历史转录只有标题和正文。只给返回值补编辑落点，不追写会话，也不绑定后续回合。
func projectPreview(e *Event, scope string) {
	if e.Type != schemelib.ChatEventTypeAssistantMessage {
		return
	}
	doc, ok := e.Data["documentPreview"].(map[string]any)
	if !ok || doc["repo"] != nil || doc["path"] != nil || doc["scope"] != nil {
		return
	}
	if content, _ := doc["content"].(string); strings.TrimSpace(content) == "" {
		return
	}
	if scope == "" {
		scope = "global"
	}
	doc = maps.Clone(doc)
	doc["kind"], doc["scope"] = schemelib.KindDoc, scope
	e.Data = maps.Clone(e.Data)
	e.Data["documentPreview"] = doc
}
