package apiserver

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/yamldoc"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// Old installations may have an earlier root Scheme. Read the shipped
// declaration once so preview and preflight always share the same baseline.
var defaultDocRefFields = sync.OnceValue(func() map[string][]string {
	var doc struct {
		Spec struct {
			Conventions struct {
				Context struct {
					Fields map[string][]string `yaml:"documentRefFields"`
				}
			}
		}
	}
	if err := yaml.Unmarshal(setup.DefaultScheme(), &doc); err != nil {
		panic(err)
	}
	return doc.Spec.Conventions.Context.Fields
})

func refTargetKind(raw any) string {
	value, _ := raw.(string)
	if m, ok := raw.(map[string]any); ok {
		kind, _ := m[schemelib.EnvelopeFieldKind].(string)
		name, _ := m["name"].(string)
		scope, _ := m["scope"].(string)
		if scope == "" {
			scope = "global"
		}
		if kind != "" && name != "" {
			value = kind + "/" + scope + "/" + name
		} else {
			for _, field := range []string{"doc", "id", "ref"} {
				if str, ok := m[field].(string); ok && str != "" {
					value = str
					break
				}
			}
		}
	}
	ref, _, _ := strings.Cut(strings.TrimSpace(value), "#")
	if strings.HasPrefix(ref, "core://") || strings.HasPrefix(ref, "self://") {
		ref = strings.Replace(ref, "://", "/", 1)
	}
	if strings.ContainsAny(ref, "\\:?\r\n\x00%") {
		return ""
	}
	parts := strings.Split(ref, "/")
	for _, p := range parts {
		if p == "" || p == ".." || p == "." || p == ".git" {
			return ""
		}
	}
	if strings.HasSuffix(ref, ".md") {
		if parts[0] == "DesignDoc" && len(parts) < 3 || docrepo.ValidateDocPath(ref) != nil {
			return ""
		}
		return "DesignDoc"
	}
	if len(parts) < 3 || parts[0] == "DesignDoc" || strings.ContainsAny(ref, " \t") {
		return ""
	}
	return parts[0]
}

// Only read declarations. A code block illustrating a malformed reference
// in Markdown must never prevent writing its containing document.
func validateDocumentRefs(content []byte, fields map[string][]string) error {
	if !bytes.HasPrefix(content, []byte("---")) {
		return nil
	}
	front := yamldoc.FirstDocument(content)
	if len(front) == len(content) {
		return nil
	}
	var root map[string]any
	if yaml.Unmarshal(front, &root) != nil {
		return nil
	} // malformed YAML belongs to the existing document checks
	spec, _ := root[schemelib.EnvelopeFieldSpec].(map[string]any)
	parts := []any{root, root[schemelib.EnvelopeFieldMetadata], spec, spec[schemelib.CatalogFieldMetadata]}
	flow, _ := spec[schemelib.ConnectorOpsFieldFlow].(map[string]any)
	for _, raw := range []any{spec[schemelib.WorkflowFieldPhases], spec[schemelib.CatalogFieldNodes], flow["nodes"]} {
		nodes, _ := raw.([]any)
		parts = append(parts, nodes...)
	}
	for _, part := range parts {
		node, _ := part.(map[string]any)
		for field, allowed := range fields {
			value := node[field]
			if value == nil || value == "" {
				continue
			}
			items, ok := value.([]any)
			if !ok {
				items = []any{value}
			}
			for _, item := range items {
				if kind := refTargetKind(item); kind == "" || !slices.Contains(allowed, kind) {
					return fmt.Errorf("文档引用 %s 的地址或类型不符合 Scheme，允许类型 %v", field, allowed)
				}
			}
		}
	}
	return nil
}
