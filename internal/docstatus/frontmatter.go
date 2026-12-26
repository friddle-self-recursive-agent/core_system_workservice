package docstatus

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// Frontmatter is the document classification metadata read from Markdown
// frontmatter. Sidecar values take precedence; this is the fallback used by
// apply events and environment discovery when a document only declares
// metadata in its body header.
type Frontmatter struct {
	DocType      string
	DocScope     string
	Environments []string
}

// ParseFrontmatter reads docType/docScope/environment(s) from a leading YAML
// frontmatter block (same document shape as contextidx.ParseDesignDoc).
func ParseFrontmatter(content []byte) Frontmatter {
	var out Frontmatter
	text := strings.ReplaceAll(string(content), "\r\n", "\n")
	if !strings.HasPrefix(text, "---") {
		return out
	}
	lines := strings.Split(text, "\n")
	if strings.TrimSpace(lines[0]) != "---" {
		return out
	}
	closeIdx := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			closeIdx = i
			break
		}
	}
	if closeIdx < 0 {
		return out
	}
	var root map[string]any
	if yaml.Unmarshal([]byte(strings.Join(lines[1:closeIdx], "\n")), &root) != nil {
		return out
	}
	meta, _ := root["metadata"].(map[string]any)
	for _, container := range []map[string]any{meta, root} {
		if container == nil {
			continue
		}
		if out.DocType == "" {
			if v, ok := container["docType"].(string); ok && strings.TrimSpace(v) != "" {
				out.DocType = strings.TrimSpace(v)
			}
		}
		if out.DocScope == "" {
			for _, key := range []string{"docScope", "documentScope"} {
				if v, ok := container[key].(string); ok && strings.TrimSpace(v) != "" {
					out.DocScope = strings.ToLower(strings.TrimSpace(v))
					break
				}
			}
		}
		for _, key := range []string{"environment", "environments"} {
			out.Environments = append(out.Environments, normalizeEnvValue(container[key])...)
		}
	}
	out.Environments = normalizeEnvs(out.Environments)
	return out
}

func normalizeEnvValue(v any) []string {
	var out []string
	switch value := v.(type) {
	case string:
		out = append(out, strings.Split(value, ",")...)
	case []any:
		for _, item := range value {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
	case []string:
		out = append(out, value...)
	}
	return out
}

func normalizeEnvs(list []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range list {
		v = strings.ToLower(strings.TrimSpace(v))
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// MergeScope applies sidecar precedence: a non-empty sidecar docScope wins
// over frontmatter docScope.
func MergeScope(sidecarScope, frontmatterScope string) string {
	if v := strings.ToLower(strings.TrimSpace(sidecarScope)); v != "" {
		return v
	}
	return strings.ToLower(strings.TrimSpace(frontmatterScope))
}

// MergeEnvironments applies sidecar precedence: a non-empty sidecar list wins
// over frontmatter environments.
func MergeEnvironments(sidecarEnvs, frontmatterEnvs []string) []string {
	if len(normalizeEnvs(sidecarEnvs)) > 0 {
		return normalizeEnvs(sidecarEnvs)
	}
	return normalizeEnvs(frontmatterEnvs)
}
