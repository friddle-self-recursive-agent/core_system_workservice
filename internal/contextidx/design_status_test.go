package contextidx

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type fixtureStatusSource struct {
	docs   map[string][]byte
	status map[string]string
	scope  map[string]string
	env    map[string][]string
}

func (s *fixtureStatusSource) List() ([]DesignFile, error) {
	var out []DesignFile
	for path := range s.docs {
		out = append(out, DesignFile{Repo: "team", Path: path})
	}
	return out, nil
}
func (s *fixtureStatusSource) Read(repo, path string) ([]byte, error)   { return s.docs[path], nil }
func (s *fixtureStatusSource) Status(repo, path string) (string, error) { return s.status[path], nil }
func (s *fixtureStatusSource) DocScope(repo, path string) string        { return s.scope[path] }
func (s *fixtureStatusSource) Environments(repo, path string) []string  { return s.env[path] }

func TestReferenceAndDevopsStatusMarkedInContext(t *testing.T) {
	src := &fixtureStatusSource{
		docs: map[string][]byte{
			"systems/shop/docs/tips.md": []byte("---\ndocType: Desc\ntags: [topic:coupon]\n---\n# Tips\n\ncouponfallback secret-free steps\n"),
			"systems/shop/docs/env.md":  []byte("---\ndocType: Desc\ntags: [topic:env]\n---\n# Env\n\nstagingurl\n"),
		},
		status: map[string]string{
			"systems/shop/docs/tips.md": "reference",
			"systems/shop/docs/env.md":  "active",
		},
		scope: map[string]string{"systems/shop/docs/env.md": "devops"},
		env:   map[string][]string{"systems/shop/docs/env.md": {"test"}},
	}
	ix := New(nil, nil)
	if err := ix.BuildDesignDocs(src); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, word string }{
		{"systems/shop/docs/tips.md", "couponfallback"},
		{"systems/shop/docs/env.md", "stagingurl"},
	} {
		hits := ix.Find(FindQuery{Q: tc.word, RequireContentMatch: true, K: 4})
		if len(hits) != 1 || !hits[0].Doc.ReferenceOnly {
			t.Fatalf("%s not marked reference-only: %+v", tc.path, hits)
		}
	}
	doc, ok := ix.Get(schemelib.KindDoc, DesignDocScope("team"), "systems/shop/docs/env.md")
	if !ok || doc.DocScope != "devops" || len(doc.Environments) != 1 || !doc.ReferenceOnly {
		t.Fatalf("env doc projection: %+v", doc)
	}
	pack := Assemble(ix, []string{"topic:coupon"}, nil, nil, 4)
	if !strings.Contains(pack.Prompt, "参考资料（仅参考，不是需求或验收依据）") || !strings.Contains(pack.Prompt, "[仅参考]") {
		t.Fatalf("prompt missing reference marking: %s", pack.Prompt)
	}
	if strings.Contains(pack.Prompt, "【规则文档") || strings.Contains(pack.Prompt, "【docType 概念") {
		// reference docs must not be used as rule/requirement concepts
		for _, c := range append(pack.Rules, pack.Concepts...) {
			if c.ReferenceOnly {
				t.Fatalf("reference doc leaked into rules/concepts: %+v", c)
			}
		}
	}
}
