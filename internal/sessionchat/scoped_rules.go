package sessionchat

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/promptrule"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type sessionRuleRef struct {
	Scope string `json:"scope"`
	Name  string `json:"name"`
}

type scopedRules struct {
	Active    []sessionRuleRef `json:"active"`
	Truncated bool             `json:"truncated,omitempty"`
	Unloaded  bool             `json:"unloaded,omitempty"`
	prompt    string
}

// sessionRules lists global and session-scope rules from the same live store
// used by ChatMode. Built-in policy comes from the shared prompt sources.
func (s *Service) sessionRules(ctx context.Context, scope string) scopedRules {
	rules := scopedRules{
		Active: []sessionRuleRef{
			{Scope: "builtin", Name: "R-DOC-12 文档先行"},
			{Scope: "builtin", Name: "R-ENG-23 文档分层"},
		},
		prompt: promptrule.BugFirstDocRule() + promptrule.DocLayeringRule(),
	}
	lister := s.lister()
	if lister == nil {
		return rules
	}
	scopes := []string{"global"}
	if scope != "" && scope != "global" {
		scopes = append(scopes, scope)
	}
	// Bound supplementary rule content so it cannot consume the interaction budget.
	const budget = 8000
	remaining := budget
	var prompt strings.Builder
	prompt.WriteString(rules.prompt)
	for _, key := range scopes {
		list, err := lister.List(ctx, "Rule", key)
		if errors.Is(err, repository.ErrNotRegistered) {
			return rules
		}
		if err != nil {
			rules.Unloaded = true
			continue
		}
		sort.SliceStable(list, func(i, j int) bool { return list[i].Name < list[j].Name })
		for _, obj := range list {
			body := strings.TrimSpace(string(obj.Content))
			if body == "" {
				continue
			}
			label := "\n[Rule/" + key + "/" + obj.Name + "]\n"
			text := []rune(body)
			if len(text)+len([]rune(label)) > remaining {
				rules.Truncated = true
				continue
			}
			remaining -= len(text) + len([]rune(label))
			rules.Active = append(rules.Active, sessionRuleRef{Scope: key, Name: obj.Name})
			prompt.WriteString(label)
			prompt.WriteString(body)
			prompt.WriteByte('\n')
		}
	}
	rules.prompt = prompt.String()
	return rules
}
