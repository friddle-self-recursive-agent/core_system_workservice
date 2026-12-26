package apiserver

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func TestDocumentRefPreflightAndApply(t *testing.T) {
	server, _, _ := designDocsServer(t)
	for _, dry := range []bool{true, false} {
		for _, ref := range []string{"Provider/global/pay", "DesignDoc/docs/../other.md", "https://example.com/test.md", "DesignDoc/repo"} {
			status, body := postDesignDoc(t, server, "/v1/design-docs/apply", map[string]any{
				"repo": "core_design", "path": "concepts/ref-check.md", "dryRun": dry, "fieldManager": "console:editor",
				"content": "---\nspec:\n  refRules: [" + ref + "]\n---\n# Test\n",
			})
			if status != 422 || !strings.Contains(body["error"].(string), "refRules") {
				t.Fatalf("%s: %v %v", ref, status, body)
			}
		}
	}
}

func TestDocumentRefTypes(t *testing.T) {
	doc := []byte("---\nmetadata: {designRef: docs/goal.md}\nspec:\n  refRules: [Rule/global/check]\n  flow:\n    nodes:\n      - refDocs: [DesignDoc/other/docs/intro.md, {kind: Doc, name: readme}]\n---\n# Example\nrefRules: [Provider/global/pay]\n")
	if err := validateDocumentRefs(doc, defaultDocRefFields()); err != nil {
		t.Fatal(err)
	}
	s := &scheme.Scheme{}
	s.Spec.Conventions = map[string]any{"context": map[string]any{"documentRefFields": map[string]any{"refDocs": []any{"DesignDoc"}}}}
	if err := validateDocumentRefs(doc, s.DocumentRefFields(defaultDocRefFields())); err == nil || !strings.Contains(err.Error(), "refDocs") {
		t.Fatalf("custom refDocs limit: %v", err)
	}
}

func TestDocumentProviderRefType(t *testing.T) {
	good := []byte("---\ndocType: SkillDoc\nproviderRef: Provider/global/pay\n---\n# Skill\n")
	if err := validateDocumentRefs(good, defaultDocRefFields()); err != nil {
		t.Fatal(err)
	}
	bad := []byte("---\ndocType: SkillDoc\nproviderRef: ServiceDesc/global/pay\n---\n# Skill\n")
	if err := validateDocumentRefs(bad, defaultDocRefFields()); err == nil || !strings.Contains(err.Error(), "providerRef") {
		t.Fatalf("providerRef accepted non-Provider: %v", err)
	}
}
