package scheme

import (
	"strings"
	"unicode"
)

// PermissionReview is display data only. No field is used to authorize an
// action, select an executor, or advance a workflow.
type PermissionReview struct {
	Initiator, Task, Agent, SourceSystem, TargetSystem, Permission string
}

const defaultReviewTemplate = "发起方　{{initiator}}\n事项　{{task}}\n执行 Agent　{{agent}}\n所属系统　{{sourceSystem}}\n目标系统或资源　{{targetSystem}}\n申请权限　{{permission}}"

var reviewSlots = [...]string{"{{initiator}}", "{{task}}", "{{agent}}", "{{sourceSystem}}", "{{targetSystem}}", "{{permission}}"}

func (s *Scheme) PermissionReviewTemplate() string {
	if s == nil {
		return defaultReviewTemplate
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	approval, _ := s.Spec.Runtime["approval"].(map[string]any)
	text, _ := stringLeaf(approval, "reviewTemplate")
	// A malformed customization must not hide the target or permission.
	if text == "" || len(text) > 2048 || unsafeReviewText(text) {
		return defaultReviewTemplate
	}
	rest := text
	for _, key := range reviewSlots {
		if strings.Count(rest, key) != 1 {
			return defaultReviewTemplate
		}
		rest = strings.Replace(rest, key, "", 1)
	}
	if strings.ContainsAny(rest, "{}") {
		return defaultReviewTemplate
	}
	return strings.TrimSpace(text)
}

func unsafeReviewText(s string) bool {
	lower := strings.ToLower(s)
	return strings.ContainsAny(s, "<>") || strings.Contains(lower, "/approve") || strings.Contains(lower, "/reject") ||
		strings.IndexFunc(s, func(r rune) bool { return r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) }) >= 0
}

// Only substitute fixed slots once. Field content cannot introduce commands,
// formatting instructions or another round of template expansion.
func (s *Scheme) RenderPermissionReview(r PermissionReview) string {
	var pairs []string
	for i, value := range []string{r.Initiator, r.Task, r.Agent, r.SourceSystem, r.TargetSystem, r.Permission} {
		value = strings.Join(strings.Fields(value), " ")
		if value == "" || unsafeReviewText(value) || len(value) > 2048 {
			value = "未记录"
		}
		pairs = append(pairs, reviewSlots[i], value)
	}
	return strings.NewReplacer(pairs...).Replace(s.PermissionReviewTemplate())
}

// PermissionRequestOf reads only declared authorization fields. In particular
// the reviewer, approval outcome, and free-form logs cannot supply an applicant.
func PermissionRequestOf(spec map[string]any) PermissionReview {
	first := func(names ...string) string {
		for _, key := range names {
			if value, ok := spec[key].(string); ok && strings.TrimSpace(value) != "" {
				return strings.TrimSpace(value)
			}
		}
		return ""
	}
	return PermissionReview{
		Initiator: first("applicant", "workflow"), Task: first("task", "reason", "title", "summary"),
		Agent: first("grantee", "agent"), SourceSystem: first("sourceSystem"),
		TargetSystem: first("targetSystem", "target"), Permission: first("permission", "permissionKey"),
	}
}
