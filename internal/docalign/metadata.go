package docalign

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Keep YAML comments, structured tags, trace metadata and hand-authored
// references. Only entries added by a previous alignment may be retired.
type header struct {
	root     *yaml.Node
	original string
	changed  bool
}

func parseHeader(raw string) (*header, string, error) {
	if !utf8.ValidString(raw) {
		return nil, "", errors.New("文档编码不是 UTF-8")
	}
	h := &header{root: &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}}
	first, rest, ok := strings.Cut(raw, "\n")
	if !ok || strings.TrimSpace(first) != "---" {
		return h, raw, nil
	}
	for line := rest; line != ""; {
		prefix, tail, more := strings.Cut(line, "\n")
		if strings.TrimRight(prefix, " \t\r") == "---" {
			front := rest[:len(rest)-len(line)]
			var n yaml.Node
			var check map[string]any
			if yaml.Unmarshal([]byte(front), &n) != nil || yaml.Unmarshal([]byte(front), &check) != nil {
				break
			}
			if len(n.Content) > 0 {
				if n.Content[0].Kind != yaml.MappingNode {
					break
				}
				h.root = n.Content[0]
			}
			h.original = raw[:len(raw)-len(tail)]
			return h, tail, nil
		}
		if !more {
			break
		}
		line = tail
	}
	return nil, "", errors.New("请先修正 YAML 文档头")
}

func field(n *yaml.Node, key string) *yaml.Node {
	if n != nil && n.Kind == yaml.MappingNode {
		for i := 0; i < len(n.Content); i += 2 {
			if n.Content[i].Value == key {
				return n.Content[i+1]
			}
		}
	}
	return nil
}

func (h *header) get(k string) string {
	for _, n := range []*yaml.Node{field(h.root, "metadata"), h.root} {
		if v := field(n, k); v != nil && v.Value != "" {
			return strings.TrimSpace(v.Value)
		}
	}
	return ""
}

func (h *header) set(k string, value *yaml.Node) {
	for i := 0; i < len(h.root.Content); i += 2 {
		if h.root.Content[i].Value != k {
			continue
		}
		if value == nil {
			h.root.Content = slices.Delete(h.root.Content, i, i+2)
		} else {
			h.root.Content[i+1] = value
		}
		h.changed = true
		return
	}
	if value != nil {
		h.root.Content = append(h.root.Content, scalar(k), value)
		h.changed = true
	}
}
func scalar(s string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s} }
func (h *header) render(body string) (string, error) {
	if !h.changed {
		return h.original + body, nil
	}
	data, err := yaml.Marshal(h.root)
	if err != nil {
		return "", err
	}
	return "---\n" + string(data) + "---\n" + body, nil
}

type managed struct {
	Tags []string `yaml:"tags,omitempty"`
	Refs []string `yaml:"refs,omitempty"`
}

func itemKey(n *yaml.Node) string {
	if n.Kind == yaml.ScalarNode {
		return strings.TrimSpace(n.Value)
	}
	if tag := field(n, "tag"); tag != nil {
		for _, key := range []string{"tag_type", "tagType"} {
			if t := field(n, key); t != nil && t.Value != "" {
				return t.Value + ":" + tag.Value
			}
		}
		return tag.Value
	}
	return ""
}
func (h *header) mergeList(key string, previous, wanted []string) ([]string, error) {
	current := field(h.root, key)
	next := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	seen := map[string]bool{}
	if current != nil {
		switch {
		case current.Kind == yaml.SequenceNode:
			next.Style = current.Style
			for _, v := range current.Content {
				k := itemKey(v)
				if k != "" && (seen[k] || v.Kind == yaml.ScalarNode && slices.Contains(previous, k)) {
					continue
				}
				seen[k] = true
				next.Content = append(next.Content, v)
			}
		case key == "tags" && current.Kind == yaml.MappingNode:
			for i := 0; i < len(current.Content); i += 2 {
				values := []*yaml.Node{current.Content[i+1]}
				if values[0].Kind == yaml.SequenceNode {
					values = values[0].Content
				}
				for _, v := range values {
					if v.Kind != yaml.ScalarNode {
						return nil, errors.New("请核对 tags 格式")
					}
					k := current.Content[i].Value + ":" + v.Value
					if !seen[k] {
						next.Content = append(next.Content, scalar(k))
						seen[k] = true
					}
				}
			}
		case current.Kind == yaml.ScalarNode && current.Tag == "!!str":
			next.Content = append(next.Content, current)
			seen[current.Value] = true
		default:
			return nil, fmt.Errorf("请核对 %s 格式", key)
		}
	}
	var added []string
	for _, k := range wanted {
		if seen[k] {
			continue
		}
		seen[k] = true
		next.Content = append(next.Content, scalar(k))
		added = append(added, k)
	}
	if current == nil && len(next.Content) == 0 {
		return added, nil
	}
	if current == nil || current.Kind != yaml.SequenceNode || !slices.EqualFunc(current.Content, next.Content, func(a, b *yaml.Node) bool {
		return a == b || a.Kind == yaml.ScalarNode && b.Kind == a.Kind && a.Value == b.Value
	}) {
		h.set(key, next)
	}
	return added, nil
}

func (h *header) classify(system, typ string, tags, refs []string) error {
	var old, next managed
	if prior := field(h.root, "docAlignment"); prior != nil {
		if err := prior.Decode(&old); err != nil {
			return errors.New("请核对 docAlignment 格式")
		}
	}
	for _, v := range [][2]string{{"system", system}, {"docType", typ}} {
		if v[1] != "" && h.get(v[0]) == "" {
			h.set(v[0], scalar(v[1]))
		}
	}
	all := []string{"system:" + system}
	if typ != "" {
		all = append(all, "doc:"+strings.ToLower(typ))
	}
	var err error
	if next.Tags, err = h.mergeList("tags", old.Tags, append(all, tags...)); err != nil {
		return err
	}
	if next.Refs, err = h.mergeList("refs", old.Refs, refs); err != nil {
		return err
	}
	if !reflect.DeepEqual(next, old) {
		n := new(yaml.Node)
		if err := n.Encode(next); err != nil {
			return err
		}
		h.set("docAlignment", n)
	}
	return nil
}
