// trigger_labels.go —— #336 待修 3：apply 通路结构化触发元数据 labels 校验、写入对象
// metadata.labels 与 apply_log 留痕回链（R-CTX-7：core/trigger-run / core/trigger-event /
// core/trigger-issue / core/trigger-kind / core/lesson-repeat）。
//
// 纪律：
//   - 正文（YAML metadata.labels 或 Markdown frontmatter labels/metadata.labels）携带的
//     触发标签在准入前强校验词形（越词=ErrTriggerLabelInvalid → HTTP 400 拒，不静默归一）；
//   - 请求侧显式传入的 Options.TriggerLabels 经校验后写入对象 metadata.labels，保证对象
//     元信息与 apply_log 留痕同源；
//   - 未携带触发标签时零翻转（既有 apply 行为与 reasonRef 完全不变）。
package apply

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// ErrTriggerLabelInvalid 触发元数据 labels 词形非法（映射 HTTP 400）。
var ErrTriggerLabelInvalid = errors.New("apply: 触发元数据 labels 词形非法")

// R-CTX-7 结构化触发元数据 labels 键集（与 lint/gen-metadatainfo.mjs / docrepo 同源）。
const (
	LabelTriggerRun   = "core/trigger-run"
	LabelTriggerEvent = "core/trigger-event"
	LabelTriggerIssue = "core/trigger-issue"
	LabelTriggerKind  = "core/trigger-kind"
	LabelLessonRepeat = "core/lesson-repeat"
)

var triggerLabelOrder = []string{
	LabelTriggerRun,
	LabelTriggerEvent,
	LabelTriggerIssue,
	LabelTriggerKind,
	LabelLessonRepeat,
}

var triggerLabelPatterns = map[string]struct {
	re   *regexp.Regexp
	hint string
}{
	LabelTriggerRun:   {regexp.MustCompile(`^[0-9]{1,18}$`), "须纯数字 run 序号"},
	LabelTriggerEvent: {regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`), "字母数字起，容 _ . : -"},
	LabelTriggerIssue: {regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./:#-]{0,191}$`), "字母数字起，容 / . # - :"},
	LabelTriggerKind:  {regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`), "字母数字起，容 _ . : -"},
	LabelLessonRepeat: {regexp.MustCompile(`^[1-9][0-9]{0,5}$`), "须正整数重复计数"},
}

// IsTriggerLabelKey 判断键是否属于 R-CTX-7 结构化触发元数据键集。
func IsTriggerLabelKey(k string) bool {
	_, ok := triggerLabelPatterns[strings.TrimSpace(k)]
	return ok
}

// ValidateTriggerLabels 校验结构化触发标签词形；忽略非触发键与空值，越词返回 ErrTriggerLabelInvalid。
func ValidateTriggerLabels(labels map[string]string) error {
	for _, k := range triggerLabelOrder {
		v, ok := labels[k]
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		rule := triggerLabelPatterns[k]
		if !rule.re.MatchString(v) {
			return fmt.Errorf("%w: %s 词形非法（%s）: %q", ErrTriggerLabelInvalid, k, rule.hint, v)
		}
	}
	return nil
}

// ExtractTriggerLabels 从对象正文（YAML metadata.labels 或 MD frontmatter labels/metadata.labels）
// 提取结构化触发标签并强校验词形。无触发标签或非结构化正文返回 (nil, nil)。
func ExtractTriggerLabels(content []byte) (map[string]string, error) {
	if len(bytes.TrimSpace(content)) == 0 {
		return nil, nil
	}
	rawYAML, _ := splitFrontmatterYAML(content)
	if len(bytes.TrimSpace(rawYAML)) == 0 {
		return nil, nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(rawYAML, &doc); err != nil || len(doc.Content) == 0 {
		return nil, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, nil
	}
	found := map[string]string{}
	// 顶层 labels（MD frontmatter 常见形态）先读，metadata.labels 优先级更高
	collectTriggerLabelsFromNode(yamlMapGet(root, "labels"), found)
	if meta := yamlMapGet(root, "metadata"); meta != nil && meta.Kind == yaml.MappingNode {
		collectTriggerLabelsFromNode(yamlMapGet(meta, "labels"), found)
	}
	if len(found) == 0 {
		return nil, nil
	}
	if err := ValidateTriggerLabels(found); err != nil {
		return nil, err
	}
	return found, nil
}

// MergeTriggerLabelsIntoContent 把校验通过的触发标签写入对象 metadata.labels（YAML）或
// frontmatter metadata.labels/labels（Markdown）。无有效触发标签时原样返回。
func MergeTriggerLabelsIntoContent(content []byte, labels map[string]string) ([]byte, error) {
	clean := filterTriggerLabels(labels)
	if len(clean) == 0 {
		return content, nil
	}
	if err := ValidateTriggerLabels(clean); err != nil {
		return nil, err
	}
	rawYAML, body := splitFrontmatterYAML(content)
	hasFM := body != nil
	if len(bytes.TrimSpace(rawYAML)) == 0 {
		return content, nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(rawYAML, &doc); err != nil || len(doc.Content) == 0 {
		return content, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return content, nil
	}
	// MD frontmatter 若本身无 metadata: 块但已有顶层 labels:，写回顶层 labels；否则统一写 metadata.labels
	var target *yaml.Node
	if hasFM && yamlMapGet(root, "metadata") == nil && yamlMapGet(root, "labels") != nil {
		target = ensureYAMLMappingKey(root, "labels")
	} else {
		meta := ensureYAMLMappingKey(root, "metadata")
		target = ensureYAMLMappingKey(meta, "labels")
	}
	for _, k := range triggerLabelOrder {
		if v, ok := clean[k]; ok {
			setYAMLScalar(target, k, v)
		}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return nil, fmt.Errorf("apply: 重编码 metadata.labels 失败: %w", err)
	}
	_ = enc.Close()
	if hasFM {
		out := append([]byte("---\n"), buf.Bytes()...)
		if !bytes.HasSuffix(out, []byte("\n")) {
			out = append(out, '\n')
		}
		out = append(out, []byte("---\n")...)
		out = append(out, body...)
		return out, nil
	}
	return buf.Bytes(), nil
}

// FormatTriggerReasonRef 把结构化触发标签按稳定序拼入 reasonRef 以便落 apply_log 留痕。
// 空标签集原样返回 baseReasonRef（零翻转）。
func FormatTriggerReasonRef(baseReasonRef string, labels map[string]string) string {
	compact := CompactTriggerLabels(labels)
	if compact == "" {
		return baseReasonRef
	}
	base := strings.TrimSpace(baseReasonRef)
	if base == "" {
		return compact
	}
	if strings.Contains(base, compact) {
		return base
	}
	return base + "|" + compact
}

// CompactTriggerLabels 稳定序紧凑词形：core/trigger-run=28886;core/trigger-issue=...
func CompactTriggerLabels(labels map[string]string) string {
	parts := make([]string, 0, len(triggerLabelOrder))
	for _, k := range triggerLabelOrder {
		if v := strings.TrimSpace(labels[k]); v != "" {
			parts = append(parts, k+"="+v)
		}
	}
	return strings.Join(parts, ";")
}

func filterTriggerLabels(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := map[string]string{}
	for _, k := range triggerLabelOrder {
		if v := strings.TrimSpace(in[k]); v != "" {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mergeTriggerMaps(base, override map[string]string) map[string]string {
	out := map[string]string{}
	for _, k := range triggerLabelOrder {
		if v := strings.TrimSpace(base[k]); v != "" {
			out[k] = v
		}
		if v := strings.TrimSpace(override[k]); v != "" {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// splitFrontmatterYAML 若 content 以 `---\n...\n---` 围栏起头，返回 (frontmatter, body)；
// 否则把整文视作 YAML 返回 (content, nil)。
func splitFrontmatterYAML(content []byte) (yamlPart []byte, body []byte) {
	if !bytes.HasPrefix(content, []byte("---")) {
		return content, nil
	}
	lines := bytes.Split(content, []byte("\n"))
	if len(lines) < 3 || string(bytes.TrimSpace(lines[0])) != "---" {
		return content, nil
	}
	for i := 1; i < len(lines); i++ {
		if string(bytes.TrimSpace(lines[i])) == "---" {
			return bytes.Join(lines[1:i], []byte("\n")), bytes.Join(lines[i+1:], []byte("\n"))
		}
	}
	return content, nil
}

func yamlMapGet(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func collectTriggerLabelsFromNode(n *yaml.Node, out map[string]string) {
	if n == nil {
		return
	}
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := strings.TrimSpace(n.Content[i].Value)
			v := strings.TrimSpace(n.Content[i+1].Value)
			if IsTriggerLabelKey(k) && v != "" {
				out[k] = v
			}
		}
	case yaml.SequenceNode:
		for _, item := range n.Content {
			if item.Kind == yaml.MappingNode {
				collectTriggerLabelsFromNode(item, out)
			}
		}
	}
}

func ensureYAMLMappingKey(parent *yaml.Node, key string) *yaml.Node {
	if existing := yamlMapGet(parent, key); existing != nil && existing.Kind == yaml.MappingNode {
		return existing
	}
	val := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for i := 0; i+1 < len(parent.Content); i += 2 {
		if parent.Content[i].Value == key {
			parent.Content[i+1] = val
			return val
		}
	}
	parent.Content = append(parent.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		val,
	)
	return val
}

func setYAMLScalar(m *yaml.Node, key, val string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: val}
			return
		}
	}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: val},
	)
}
