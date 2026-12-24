package yamldoc

import (
	"bytes"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// DocumentClass reads only declared fields. In particular a Markdown example
// containing docType must never suppress a lifecycle event.
func DocumentClass(content []byte) (docType, parent string, err error) {
	if !bytes.Contains(content, []byte("docType")) && !bytes.Contains(content, []byte("parentRef")) {
		return "", "", nil
	}
	raw := FirstDocument(content)
	if len(raw) == len(content) && bytes.HasPrefix(bytes.TrimSpace(content), []byte("---")) {
		return "", "", nil
	}
	var n yaml.Node
	if yaml.Unmarshal(raw, &n) != nil || len(n.Content) != 1 {
		return "", "", nil
	}
	root := n.Content[0]
	for _, container := range []*yaml.Node{field(root, "metadata"), root} {
		if v := field(container, "docType"); docType == "" && v != nil && v.Kind == yaml.ScalarNode {
			docType = strings.TrimSpace(v.Value)
		}
		if v := field(container, "parentRef"); v != nil && v.Tag != "!!null" {
			if v.Kind != yaml.ScalarNode || v.Tag != "!!str" {
				return docType, "", fmt.Errorf("parentRef 只能填写一个上级文档地址")
			}
			value := strings.TrimSpace(v.Value)
			if parent != "" && value != "" && parent != value {
				return docType, "", fmt.Errorf("文档只能声明一个上级")
			}
			if value != "" {
				parent = value
			}
		}
	}
	return docType, parent, nil
}
