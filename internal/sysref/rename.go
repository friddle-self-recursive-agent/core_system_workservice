package sysref

import (
	"bytes"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// StaleRenameDeclarations reports old-system references in live structured
// fields. Markdown body and descriptive text are deliberately excluded.
func StaleRenameDeclarations(raw []byte, old string) ([]string, error) {
	header := raw
	markdown := bytes.HasPrefix(raw, []byte("---\n"))
	if markdown {
		var ok bool
		header, _, ok = bytes.Cut(raw[4:], []byte("\n---\n"))
		if !ok {
			return nil, fmt.Errorf("missing markdown front matter fence")
		}
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(header, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("missing declaration map")
	}
	root := doc.Content[0]
	var out []string
	var walk func(*yaml.Node, string, string)
	walk = func(node *yaml.Node, path, field string) {
		if node == nil || Protected(field) {
			return
		}
		switch node.Kind {
		case yaml.MappingNode:
			for i := 0; i+1 < len(node.Content); i += 2 {
				key := node.Content[i].Value
				switch key {
				case "status", "history", "description", "content", "prompt", "examples", "evidence", "title", "source":
					continue
				}
				walk(node.Content[i+1], path+"."+key, key)
			}
		case yaml.SequenceNode:
			for _, child := range node.Content {
				walk(child, path+"[]", field)
			}
		case yaml.ScalarNode:
			if node.Tag != "!!str" && node.Tag != "" {
				return
			}
			value := node.Value
			key := strings.ToLower(field)
			if value == "system://"+old || strings.HasPrefix(value, "system://"+old+"/") {
				out = append(out, value)
				return
			}
			if value == "System/"+old || value == "Scope/global/"+old || value == "Scope/builtin/"+old {
				out = append(out, value)
				return
			}
			parts := strings.Split(value, "/")
			if Valid(value) && len(parts) >= 3 && parts[1] == old {
				out = append(out, value)
				return
			}
			if value == old && (key == "system" || key == "systemref" || key == "scope" || key == "scoperef" || key == "ownersystem" || key == "targetsystem" || key == "workflowscope" || key == "parent" || key == "name" && strings.Contains(path, ".scopes[].name")) {
				out = append(out, value)
				return
			}
			referenceField := strings.HasSuffix(key, "ref") || strings.HasSuffix(key, "refs") || key == "docs"
			if referenceField && (strings.HasPrefix(value, old+"/") || strings.HasPrefix(value, "systems/"+old+"/") || strings.Contains(value, "/systems/"+old+"/")) {
				out = append(out, value)
			}
		}
	}
	if markdown {
		walk(root, "frontmatter", "frontmatter")
		return out, nil
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		key, node := root.Content[i].Value, root.Content[i+1]
		if key == "spec" {
			walk(node, "spec", "spec")
		}
		if key == "metadata" && node.Kind == yaml.MappingNode {
			for j := 0; j+1 < len(node.Content); j += 2 {
				if node.Content[j].Value == "refs" {
					walk(node.Content[j+1], "metadata.refs", "refs")
				}
			}
		}
	}
	return out, nil
}
