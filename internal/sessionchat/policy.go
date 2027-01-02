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

func (s *Service) resolveChat(ctx context.Context, scope, ref string) (ModeRoute, *sessionpolicy.Effective, error) {
	route, err := s.modeAdapter().Resolve(ctx, scope)
	if err != nil || !s.Schemes {
		return route, nil, err
	}
	if ref != "" && !sessionpolicy.IsChat(ref) {
		return route, nil, fmt.Errorf("需要 ChatScheme 引用")
	}
	policy, err := sessionpolicy.Resolve(ctx, s.Objects, scope, ref, nil)
	if err != nil {
		return route, nil, err
	}
	if len(policy.Rules.RequiredInputs)+len(policy.Rules.RequiredOutputs) > 0 {
		return route, nil, fmt.Errorf("对话无法满足 Worker 输入输出规则")
	}
	enabled := 0
	allowedModes := canonicalModeList(policy.Plan.Modes)
	for i := range route.Modes {
		m := &route.Modes[i]
		m.Enabled = m.Enabled && slices.Contains(allowedModes, m.Name)
		if m.Enabled {
			enabled++
		}
		m.RefRules = sessionpolicy.Union(policy.Plan.RefRules, m.RefRules)
		m.RefDocs = slices.DeleteFunc(sessionpolicy.Union(policy.Plan.RefDocs, m.RefDocs), func(ref string) bool { return slices.Contains(m.RefRules, ref) })
		m.Template = policy.Plan.Template
		m.Tools = slices.DeleteFunc(m.Tools, func(name string) bool {
			return name == ToolGraphSearch && (!policy.Memory.Uses(sessionpolicy.GraphitiSource) || slices.Contains(policy.Rules.DeniedTools, ToolContextFind)) || slices.Contains(policy.Rules.DeniedTools, name)
		})
		if !m.Enabled && route.Fixed == m.Name {
			return route, nil, fmt.Errorf("固定模式未在 ChatScheme 启用")
		}
	}
	if enabled == 0 {
		return route, nil, fmt.Errorf("ChatScheme 与当前作用域没有共同启用的模式")
	}
	return route, &policy, nil
}

func recentHistory(events []Event, m sessionpolicy.Memory, now time.Time) string {
	if !m.Uses("history") || m.HistoryTurns < 1 {
		return ""
	}
	cutoff := now.Add(-time.Duration(m.TTLMinutes) * time.Minute).UnixMilli()
	var lines []string
	turns := 0
	for i := len(events) - 1; i >= 0 && turns < m.HistoryTurns; i-- {
		e := events[i]
		if startsNewTask(e) {
			break
		}
		if e.Time < cutoff || e.Type != schemelib.ChatEventTypeUserMessage && e.Type != schemelib.ChatEventTypeAssistantMessage && e.Type != schemelib.ChatEventTypeAssistantTask && e.Type != schemelib.ChatEventTypeAssistantWorkflow {
			continue
		}
		if leakedReply(e) {
			continue
		}
		if e.Type == schemelib.ChatEventTypeUserMessage {
			turns++
		}
		var blocks []struct{ Type, Text string }
		if doc := e.Data["documentPreview"]; doc != nil {
			raw, _ := json.Marshal(doc)
			lines = append(lines, e.Type+" 文档草稿 "+string(raw))
			continue
		}
		b, _ := json.Marshal(e.Data["content"])
		if json.Unmarshal(b, &blocks) != nil {
			continue
		}
		for _, block := range blocks {
			if block.Type == schemelib.ChatBlockTypeText && block.Text != "" {
				lines = append(lines, e.Type+" "+block.Text)
			}
		}
	}
	slices.Reverse(lines)
	runes := []rune(strings.Join(lines, "\n"))
	if len(runes) > m.MaxChars {
		runes = runes[len(runes)-m.MaxChars:]
	}
	return string(runes)
}

// PolicyForRequest honors the session's scope and selected scheme for console
// operations, including design review. External sessions use the host default.
func (s *Service) PolicyForRequest(r *http.Request, id, scope string) (sessionpolicy.Effective, error) {
	ref := ""
	if s != nil && id != "" {
		s.mu.Lock()
		if sess := s.sessions()[id]; sess != nil {
			if !sessionVisible(r, sess) {
				s.mu.Unlock()
				return sessionpolicy.Effective{}, fmt.Errorf("会话不可见")
			}
			scope, ref = sess.Scope, sess.ChatSchemeRef
		}
		s.mu.Unlock()
	}
	if s == nil {
		return sessionpolicy.Resolve(r.Context(), nil, scope, ref, nil)
	}
	return sessionpolicy.Resolve(r.Context(), s.Objects, scope, ref, nil)
}
