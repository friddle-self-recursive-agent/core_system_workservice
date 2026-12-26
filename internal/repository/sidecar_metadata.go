package repository

import (
	"sort"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type SidecarTag struct {
	Tag       string `json:"tag"`
	TagType   string `json:"tag_type,omitempty"`
	Relevance *int   `json:"relevance,omitempty"`
}

type SidecarMetadata struct {
	Tags         []SidecarTag   `json:"tags,omitempty"`
	Importance   *int           `json:"importance,omitempty"`
	TagRelevance map[string]int `json:"tagRelevance,omitempty"`
	// Status 文档状态（顶层 `status: active|reference`）：reference 不触发系统同步。
	Status string `json:"status,omitempty"`
	// DocScope 文档范围元数据（顶层 `docScope` / `scope`）：与版本、状态正交；
	// 例如 devops 范围的文档只作参考资料，不进入需求/验收与同步触发。
	DocScope string `json:"docScope,omitempty"`
	// Environments 环境关联（environment/environments）：环境文档/环境参考文档归入指定环境。
	Environments []string `json:"environments,omitempty"`
	// Disabled 文档停用标记（顶层 `disabled: true`）：停用文档不进搜索与目录，直链仍可读。
	Disabled bool `json:"disabled,omitempty"`
}

func metadataScore(v any) *int {
	var n int
	switch value := v.(type) {
	case int:
		n = value
	case string:
		i, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return nil
		}
		n = i
	default:
		return nil
	}
	if n < 0 || n > 100 {
		return nil
	}
	return &n
}

// Read the YAML structure, including multiline and inline entries. Keep
// absent values distinct from an explicit zero until presentation.
func ReadSidecarMetadata(content string) (SidecarMetadata, bool) {
	var m SidecarMetadata
	var root map[string]any
	if strings.TrimSpace(content) == "" || yaml.Unmarshal([]byte(content), &root) != nil {
		return m, false
	}
	nested, _ := root[schemelib.EnvelopeFieldMetadata].(map[string]any)
	// 停用键顶层优先：顶层缺席才看 metadata 嵌套，SetSidecarDisabled 追加的顶层行恒为权威。
	disabled, disabledSeen := false, false
	status, statusSeen := "", false
	docScope, docScopeSeen := "", false
	envSeen := map[string]bool{}
	for _, fields := range []map[string]any{root, nested} {
		for _, key := range []string{"environment", "environments"} {
			switch raw := fields[key].(type) {
			case string:
				for _, item := range strings.Split(raw, ",") {
					if v := strings.ToLower(strings.TrimSpace(item)); v != "" && !envSeen[v] {
						m.Environments = append(m.Environments, v)
						envSeen[v] = true
					}
				}
			case []any:
				for _, item := range raw {
					if rawStr, ok := item.(string); ok {
						if v := strings.ToLower(strings.TrimSpace(rawStr)); v != "" && !envSeen[v] {
							m.Environments = append(m.Environments, v)
							envSeen[v] = true
						}
					}
				}
			}
		}
		if !docScopeSeen {
			for _, key := range []string{"docScope", "documentScope", "scope"} {
				if raw, ok := fields[key]; ok {
					if v, isString := raw.(string); isString && strings.TrimSpace(v) != "" {
						docScope, docScopeSeen = strings.ToLower(strings.TrimSpace(v)), true
						break
					}
				}
			}
		}
		if !statusSeen {
			if raw, ok := fields["status"]; ok {
				if v, isString := raw.(string); isString {
					if normalized := normalizeSidecarStatus(v); normalized != "" {
						status, statusSeen = normalized, true
					}
				}
			}
		}
		if !disabledSeen {
			if flag, ok := fields["disabled"]; ok {
				disabled, disabledSeen = sidecarTruthy(flag), true
			}
		}
		if n := metadataScore(fields["importance"]); n != nil {
			m.Importance = n
		}
		scores, _ := fields["tagRelevance"].(map[string]any)
		for key, v := range scores {
			if n := metadataScore(v); n != nil {
				if m.TagRelevance == nil {
					m.TagRelevance = map[string]int{}
				}
				m.TagRelevance[key] = *n
			}
		}
		switch tags := fields["tags"].(type) {
		case []any:
			for _, raw := range tags {
				m.appendTag(raw, "")
			}
		case map[string]any:
			keys := make([]string, 0, len(tags))
			for key := range tags {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				if names, ok := tags[key].([]any); ok {
					for _, name := range names {
						m.appendTag(name, key)
					}
				} else {
					m.appendTag(tags[key], key)
				}
			}
		}
	}
	m.Status = status
	m.DocScope = docScope
	m.Disabled = disabled
	return m, disabled || status != "" || docScope != "" || len(m.Environments) > 0 || len(m.Tags) > 0 || m.Importance != nil || len(m.TagRelevance) > 0
}

// sidecarTruthy 侧车布尔键取值：YAML 布尔与 "true"/"yes"/"on" 字符串同义（手写侧车两种形态都认）。
func sidecarTruthy(v any) bool {
	switch value := v.(type) {
	case bool:
		return value
	case string:
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "true", "yes", "on":
			return true
		}
	}
	return false
}

func (m *SidecarMetadata) appendTag(raw any, kind string) {
	t := SidecarTag{TagType: kind}
	switch item := raw.(type) {
	case string:
		t.Tag = item
		if k, v, ok := strings.Cut(item, ":"); kind == "" && ok && k != "" {
			t.TagType, t.Tag = k, v
		}
	case map[string]any:
		t.Tag, _ = item["tag"].(string)
		for _, k := range []string{"tag_type", "tagType"} {
			if typ, ok := item[k].(string); ok && typ != "" {
				t.TagType = typ
				break
			}
		}
		t.Relevance = metadataScore(item["relevance"])
	}
	t.Tag, t.TagType = strings.TrimSpace(t.Tag), strings.TrimSpace(t.TagType)
	if t.Tag != "" {
		m.Tags = append(m.Tags, t)
	}
}

// TagScore looks up a typed key before its bare name. An absent score
// may be supplied by another source or the active Scheme.
func (m SidecarMetadata) TagScore(tag, typ string) (int, bool) {
	if typ != "" {
		if score, ok := m.TagRelevance[typ+":"+tag]; ok {
			return score, true
		}
	}
	if score, ok := m.TagRelevance[tag]; ok {
		return score, true
	}
	for _, item := range m.Tags {
		if item.Tag == tag && item.TagType == typ && item.Relevance != nil {
			return *item.Relevance, true
		}
	}
	return 0, false
}

// ParseSidecarMeta preserves the catalogue and writeback API.
func ParseSidecarMeta(content string) ([]SidecarTag, int, bool) {
	m, ok := ReadSidecarMetadata(content)
	if m.Importance != nil {
		return m.Tags, *m.Importance, ok
	}
	return m.Tags, 0, ok
}
