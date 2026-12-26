// object_text.go —— 非设计文档对象（Provider/Report/SessionLog 等）的索引字段派生。
//
// 索引红线不变：关键词在索引期一次切好（find 零正文扫描）。这里只从对象自身的
// metadata/spec 结构化字段提取可检索文本、派生标签与显式关联（related refs），
// 并按敏感键过滤（auth/secret/token/password/credential 等）避免把凭据引用或
// 凭据值带进索引。设计文档的正文要点仍由 design.go 的 ParseDesignDoc 负责。
package contextidx

import (
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

var sensitiveObjectKey = regexp.MustCompile(`(?i)(secret|passw|token|credential|private|authorization|cookie|bearer|apikey|api_key|accesskey|access_key)`)

// objectKeySensitive 敏感字段整棵子树不进入索引（Provider.auth 等）。
func objectKeySensitive(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return false
	}
	switch k {
	case "auth", "headers", "env", "environment":
		return true
	}
	return sensitiveObjectKey.MatchString(k)
}

// cleanObjectValue 去掉 URL 的用户信息/查询串后参与索引（只留协议+主机+路径）。
func cleanObjectValue(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	i := strings.Index(s, "://")
	if i <= 0 {
		return s
	}
	scheme, rest := s[:i], s[i+3:]
	if cut := strings.IndexAny(rest, "/?#"); cut >= 0 {
		host, tail := rest[:cut], rest[cut:]
		if at := strings.LastIndex(host, "@"); at >= 0 {
			host = host[at+1:]
		}
		rest = host + tail
	} else if at := strings.LastIndex(rest, "@"); at >= 0 {
		rest = rest[at+1:]
	}
	if cut := strings.IndexAny(rest, "?#"); cut >= 0 {
		rest = rest[:cut]
	}
	return scheme + "://" + rest
}

// objectSpecText 从 spec 提取有界可检索文本（标量值；跳过敏感键；深度/条数/长度上限）。
func objectSpecText(spec *yaml.Node) string {
	if spec == nil {
		return ""
	}
	const maxChars = 3000
	var b strings.Builder
	used := 0
	var walk func(n *yaml.Node, key string, depth int)
	walk = func(n *yaml.Node, key string, depth int) {
		if n == nil || used >= maxChars {
			return
		}
		switch n.Kind {
		case yaml.ScalarNode:
			if key != "" && objectKeySensitive(key) {
				return
			}
			val := cleanObjectValue(n.Value)
			if val == "" {
				return
			}
			limit := 200
			if strings.EqualFold(key, "prompt") {
				limit = 400
			}
			r := []rune(val)
			if len(r) > limit {
				val = string(r[:limit])
			}
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(val)
			used += len([]rune(val))
		case yaml.MappingNode:
			if depth >= 3 {
				return
			}
			for i := 0; i+1 < len(n.Content); i += 2 {
				k := n.Content[i].Value
				if objectKeySensitive(k) {
					continue
				}
				walk(n.Content[i+1], k, depth+1)
			}
		case yaml.SequenceNode:
			if depth >= 3 {
				return
			}
			count := 0
			for _, item := range n.Content {
				if count >= 12 {
					break
				}
				count++
				walk(item, key, depth+1)
			}
		}
	}
	walk(spec, "", 0)
	return b.String()
}

// labelsText metadata/spec labels 的标量值（只入关键词，不单独派生标签）。
func labelsText(root *yaml.Node) string {
	for _, node := range []*yaml.Node{mapGet(root, "metadata"), mapGet(root, "spec")} {
		labels := mapGet(node, "labels")
		if labels == nil || labels.Kind != yaml.MappingNode {
			continue
		}
		var b strings.Builder
		for i := 0; i+1 < len(labels.Content); i += 2 {
			key := labels.Content[i].Value
			if objectKeySensitive(key) || labels.Content[i+1].Kind != yaml.ScalarNode {
				continue
			}
			if key == "core/origin" {
				continue
			}
			b.WriteByte(' ')
			b.WriteString(labels.Content[i+1].Value)
		}
		return b.String()
	}
	return ""
}

func tagValue(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" || len(raw) > 100 || strings.ContainsAny(raw, "\r\n") {
		return ""
	}
	return raw
}

func tagType(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range raw {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// objectDerivedTags 按对象形态派生标签（kind 兜底标签在 objectTags 处理）：
// Provider: provider-kind + spec.labels；Report: report/type + system；SessionLog: workflow/node/status。
func objectDerivedTags(kind string, spec *yaml.Node) []Tag {
	if spec == nil || spec.Kind != yaml.MappingNode {
		return nil
	}
	var out []Tag
	add := func(typ, value string) {
		typ, value = tagType(typ), tagValue(value)
		if typ != "" && value != "" {
			out = append(out, Tag{Tag: value, TagType: typ})
		}
	}
	switch kind {
	case schemelib.KindProvider:
		add("provider-kind", scalarOf(spec, schemelib.ProviderFieldKind))
		if labels := mapGet(spec, schemelib.ProviderFieldLabels); labels != nil && labels.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(labels.Content); i += 2 {
				key := labels.Content[i].Value
				if objectKeySensitive(key) || labels.Content[i+1].Kind != yaml.ScalarNode {
					continue
				}
				add(key, labels.Content[i+1].Value)
			}
		}
	case schemelib.KindReport:
		add("report", scalarOf(spec, schemelib.ReportFieldType))
		add("system", scalarOf(spec, schemelib.ReportFieldSystem))
	case schemelib.KindSessionLog:
		add("workflow", scalarOf(spec, schemelib.SessionLogFieldWorkflow))
		add("node", scalarOf(spec, schemelib.SessionLogFieldNode))
		if st := scalarOf(spec, schemelib.SessionLogFieldStatus); st != "" {
			add("status", st)
		}
	}
	return out
}

// objectRefRe 显式对象键形态 Kind/scope/name（至少两段；首段大写字母开头，避免命中 URL/文件路径）。
var objectRefRe = regexp.MustCompile(`[A-Z][A-Za-z0-9]{1,32}/[A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+`)

// RefsInText 从普通文本（对话消息等）提取显式对象键引用（去重、限 32 条）。
func RefsInText(text string) []string {
	if len(text) > 64*1024 {
		text = text[:64*1024]
	}
	seen := map[string]bool{}
	out := make([]string, 0, 8)
	for _, raw := range objectRefRe.FindAllString(text, 96) {
		raw = strings.TrimRight(strings.TrimSpace(raw), ".,;:)]}>\"'")
		if raw == "" || seen[raw] || len(out) >= 32 || strings.Count(raw, "/") < 2 || strings.Contains(raw, "//") {
			continue
		}
		seen[raw] = true
		out = append(out, raw)
	}
	return out
}

// relatedFromContent 从对象正文提取显式对象键引用 + trace 声明（去重、限 24 条）。
// 只入索引字段（Related 投影与关键词），不做解析期对象查找。
func relatedFromContent(content []byte, trace Trace, self string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(raw string) {
		raw = strings.TrimSpace(raw)
		raw = strings.TrimRight(raw, ".,;:)]}>\"'")
		if raw == "" || raw == self || seen[raw] || len(out) >= 24 {
			return
		}
		if strings.Count(raw, "/") < 2 || strings.Contains(raw, "//") || strings.ContainsAny(raw, " \t\r\n") {
			return
		}
		seen[raw] = true
		out = append(out, raw)
	}
	scan := content
	if len(scan) > 64*1024 {
		scan = scan[:64*1024]
	}
	for _, m := range objectRefRe.FindAllString(string(scan), 96) {
		add(m)
	}
	for _, r := range trace.Implements {
		add(r.Doc)
	}
	for _, r := range trace.Verifies {
		add(r.Doc)
	}
	for _, r := range trace.Requires {
		add(r)
	}
	return out
}

func uniqueStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
