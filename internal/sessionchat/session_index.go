package sessionchat

import (
	"context"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// ChatSessionKind/Scope 对话会话进入上下文索引时的对象键形态
// （ChatSession/chat/<session-id>）。会话仍以 chat 目录 JSON 为权威，索引是只读派生。
const (
	ChatSessionKind  = "ChatSession"
	ChatSessionScope = "chat"
)

// ChatSessionDoc 把一条对话会话投影为上下文索引条目：标题/摘要/标签/关键词/关联对象，
// 并携带 Owner/AccessScope 供读面做会话归属过滤。
func ChatSessionDoc(sess *Session) *contextidx.Doc {
	if sess == nil || strings.TrimSpace(sess.ID) == "" {
		return nil
	}
	d := &contextidx.Doc{
		Kind:        ChatSessionKind,
		Scope:       ChatSessionScope,
		Name:        sess.ID,
		Title:       strings.TrimSpace(sess.Title),
		Importance:  50,
		Owner:       sess.Creator,
		AccessScope: sess.DocumentScope,
	}
	firstUser, lastUser, dialog := chatSessionTexts(sess, 1600)
	if d.Title == "" {
		if firstUser != "" {
			d.Title = clipRunes(firstUser, 80)
		} else if lastUser != "" {
			d.Title = clipRunes(lastUser, 80)
		} else {
			d.Title = sess.ID
		}
	}
	if firstUser != "" {
		d.Digest = clipRunes(firstUser, 120)
	} else if lastUser != "" {
		d.Digest = clipRunes(lastUser, 120)
	}
	tags := []contextidx.Tag{{Tag: ChatSessionKind, TagType: "kind"}}
	if scope := strings.TrimSpace(sess.Scope); scope != "" {
		tags = append(tags, contextidx.Tag{Tag: scope, TagType: "system"})
	}
	if agent := strings.TrimSpace(sess.Agent); agent != "" {
		tags = append(tags, contextidx.Tag{Tag: agent, TagType: "agent"})
	}
	d.Tags = tags
	related := chatSessionRelated(sess, dialog)
	d.Related = related
	var kw strings.Builder
	kw.WriteString(d.Title)
	kw.WriteByte(' ')
	kw.WriteString(d.Digest)
	kw.WriteByte(' ')
	kw.WriteString(sess.Scope)
	kw.WriteByte(' ')
	kw.WriteString(sess.Agent)
	for _, tag := range tags {
		kw.WriteByte(' ')
		kw.WriteString(tag.Tag)
	}
	kw.WriteByte(' ')
	kw.WriteString(dialog)
	for _, ref := range related {
		kw.WriteByte(' ')
		kw.WriteString(ref)
	}
	d.Keywords = contextidx.Tokenize(kw.String())
	return d
}

// chatSessionTexts 提取会话首条/末条用户文本及有界对话文本（只取用户与助手文本块）。
func chatSessionTexts(sess *Session, maxRunes int) (firstUser, lastUser, dialog string) {
	var parts []string
	used := 0
	for _, ev := range sess.Events {
		if ev.Type != schemelib.ChatEventTypeUserMessage && ev.Type != schemelib.ChatEventTypeAssistantMessage &&
			ev.Type != schemelib.ChatEventTypeAssistantTask && ev.Type != schemelib.ChatEventTypeAssistantWorkflow {
			continue
		}
		if ev.Data == nil {
			continue
		}
		text := strings.TrimSpace(chatEventText(ev.Data["content"]))
		if text == "" {
			continue
		}
		if ev.Type == schemelib.ChatEventTypeUserMessage && firstUser == "" {
			firstUser = text
		}
		if ev.Type == schemelib.ChatEventTypeUserMessage {
			lastUser = text
		}
		if used >= maxRunes {
			continue
		}
		piece := clipRunes(text, 320)
		parts = append(parts, piece)
		used += len([]rune(piece))
	}
	return firstUser, lastUser, strings.Join(parts, " ")
}

// chatEventText 兼容内存形态（[]map[string]any）与 JSON 回载形态（[]any）。
func chatEventText(v any) string {
	switch blocks := v.(type) {
	case []map[string]any:
		var b strings.Builder
		for _, block := range blocks {
			if t, ok := block["text"].(string); ok {
				b.WriteString(t)
				b.WriteByte(' ')
			}
		}
		return b.String()
	case []any:
		var b strings.Builder
		for _, raw := range blocks {
			if block, ok := raw.(map[string]any); ok {
				if t, ok := block["text"].(string); ok {
					b.WriteString(t)
					b.WriteByte(' ')
				}
			}
		}
		return b.String()
	}
	return ""
}

// chatSessionRelated 会话显式关联对象：目标对象、编辑器主文档与消息里 @ 引用。
func chatSessionRelated(sess *Session, dialog string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(ref string) {
		ref = strings.TrimSpace(ref)
		if ref == "" || seen[ref] || len(out) >= 16 {
			return
		}
		seen[ref] = true
		out = append(out, ref)
	}
	if sess.Target != nil && sess.Target.Kind != "" {
		scope := sess.Target.Scope
		if scope == "" {
			scope = "global"
		}
		if sess.Target.Name != "" {
			add(sess.Target.Kind + "/" + scope + "/" + sess.Target.Name)
		}
	}
	add(sess.EditorRef)
	for i := 0; i < len(sess.Events); i++ {
		ev := sess.Events[i]
		if ev.Data == nil {
			continue
		}
		text := chatEventText(ev.Data["content"])
		for _, m := range mentionToken.FindAllStringSubmatch(text, -1) {
			if len(m) > 1 {
				add(m[1])
			}
		}
		for _, ref := range contextidx.RefsInText(text) {
			add(ref)
		}
	}
	return out
}

func clipRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n])
}

// IndexChatSession 单会话索引增量（保存会话后调用；Index 缺席=noop）。
func (s *Service) IndexChatSession(sess *Session) {
	if s == nil || s.Index == nil {
		return
	}
	if doc := ChatSessionDoc(sess); doc != nil {
		s.Index.PutDoc(doc)
	}
}

// RefreshChatSessionIndex 全量刷新内存中的对话会话索引（启动装配后调用一次）。
func (s *Service) RefreshChatSessionIndex() {
	if s == nil || s.Index == nil {
		return
	}
	s.mu.Lock()
	docs := make([]*contextidx.Doc, 0, len(s.sessions()))
	for _, sess := range s.sessions() {
		if doc := ChatSessionDoc(sess); doc != nil {
			docs = append(docs, doc)
		}
	}
	s.mu.Unlock()
	for _, doc := range docs {
		s.Index.PutDoc(doc)
	}
}

// VisibleSessionRefs 当前主体可见的对话会话索引键（ChatSession/chat/<id>），供会话
// context.find 的授权白名单与 @ 引用同口径过滤（创建者 + document scope 读权限）。
func (s *Service) VisibleSessionRefs(ctx context.Context) []string {
	if s == nil {
		return nil
	}
	actor := repository.DocumentActor(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.sessions()))
	for _, sess := range s.sessions() {
		if sess == nil || sess.ID == "" {
			continue
		}
		if sess.Creator != "" && sess.Creator != actor {
			continue
		}
		if sess.DocumentScope != "" && !repository.DocumentAllowed(ctx, sess.DocumentScope, "read") {
			continue
		}
		out = append(out, ChatSessionKind+"/"+ChatSessionScope+"/"+sess.ID)
	}
	return out
}
