package contextidx

import (
	"slices"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

func TestProviderObjectIndexedWithTagsAndRelated(t *testing.T) {
	d := ParseDoc(&repository.Object{Kind: "Provider", Scope: "global", Name: "gh", Content: []byte(`apiVersion: core/v1
kind: Provider
metadata:
  name: gh
  scope: global
spec:
  kind: generic
  endpoint: https://api.github.com
  connector: ConnectorOps/global/connectops-gh
  auth:
    scheme: bearer
    secret:
      source: "secret:gh-token"
  config:
    api: github
    baseUrl: https://api.github.com
    organization: friddle-self-recursive-agent
`)})
	if d == nil {
		t.Fatal("provider not indexed")
	}
	tags := tagKeys(d.Tags)
	for _, want := range []string{"kind:Provider", "provider-kind:generic"} {
		if !slices.Contains(tags, want) {
			t.Fatalf("provider tags = %v, missing %s", tags, want)
		}
	}
	for _, word := range []string{"github", "provider", "generic", "connectops"} {
		if !slices.Contains(d.Keywords, word) {
			t.Fatalf("provider keywords missing %q: %v", word, d.Keywords)
		}
	}
	if strings.Contains(strings.Join(d.Keywords, " "), "gh-token") || strings.Contains(strings.Join(d.Keywords, " "), "secret:") {
		t.Fatalf("secret reference leaked into keywords: %v", d.Keywords)
	}
	if !slices.Contains(d.Related, "ConnectorOps/global/connectops-gh") {
		t.Fatalf("provider related = %v", d.Related)
	}
}

func TestReportObjectIndexedWithTagsSummaryAndRelated(t *testing.T) {
	d := ParseDoc(&repository.Object{Kind: "Report", Scope: "global", Name: "diff-abc", Content: []byte(`apiVersion: core/v1
kind: Report
metadata:
  scope: global
  name: diff-abc
spec:
  type: DiffReport
  system: drama-web
  target: DesignDoc/friddle/systems/drama-web/docs/design.md
  plan: ChangePlan/drama-web/change-1
  summary: 更新设计文档并生成差异报告
`)})
	if d == nil {
		t.Fatal("report not indexed")
	}
	if d.Title != "DiffReport" {
		t.Fatalf("report title = %q", d.Title)
	}
	if !strings.Contains(d.Digest, "更新设计文档") {
		t.Fatalf("report digest = %q", d.Digest)
	}
	tags := tagKeys(d.Tags)
	for _, want := range []string{"kind:Report", "report:diffreport", "system:drama-web"} {
		if !slices.Contains(tags, want) {
			t.Fatalf("report tags = %v, missing %s", tags, want)
		}
	}
	if !slices.Contains(d.Related, "DesignDoc/friddle/systems/drama-web/docs/design.md") ||
		!slices.Contains(d.Related, "ChangePlan/drama-web/change-1") {
		t.Fatalf("report related = %v", d.Related)
	}
	if !slices.Contains(d.Keywords, "diffreport") || !slices.Contains(d.Keywords, "drama") {
		t.Fatalf("report keywords = %v", d.Keywords)
	}
}

func TestSessionLogIndexedWithWorkflowTags(t *testing.T) {
	d := ParseDoc(&repository.Object{Kind: "SessionLog", Scope: "global", Name: "session-raw-run955-develop", Content: []byte(`apiVersion: core/v1
kind: SessionLog
metadata:
  name: session-raw-run955-develop
  scope: global
spec:
  run: 955
  workflow: financial-system-development
  node: develop
  phase: Developing
  status: completed
  sessionId: session-1721e958
  prompt: 系统 financial-system，阶段 development，唯一目标 short-drama/drama-data。
`)})
	if d == nil {
		t.Fatal("session log not indexed")
	}
	tags := tagKeys(d.Tags)
	for _, want := range []string{"kind:SessionLog", "workflow:financial-system-development", "node:develop"} {
		if !slices.Contains(tags, want) {
			t.Fatalf("session log tags = %v, missing %s", tags, want)
		}
	}
	for _, word := range []string{"financial", "development", "develop", "system"} {
		if !slices.Contains(d.Keywords, word) {
			t.Fatalf("session log keywords missing %q: %v", word, d.Keywords)
		}
	}
}

func TestFindFindsProviderAndReportByContent(t *testing.T) {
	ix := New(nil, nil)
	ix.PutDoc(ParseDoc(&repository.Object{Kind: "Provider", Scope: "global", Name: "gh", Content: []byte(`apiVersion: core/v1
kind: Provider
metadata: {name: gh, scope: global}
spec: {kind: generic, endpoint: https://api.github.com, config: {api: github}}
`)}))
	ix.PutDoc(ParseDoc(&repository.Object{Kind: "Report", Scope: "global", Name: "diff-abc", Content: []byte(`apiVersion: core/v1
kind: Report
metadata: {scope: global, name: diff-abc}
spec: {type: DiffReport, system: drama-web, target: DesignDoc/friddle/systems/drama-web/docs/design.md, summary: 更新设计文档并生成差异报告}
`)}))
	if hits := ix.Find(FindQuery{Q: "github", RequireContentMatch: true, K: 5}); len(hits) != 1 || hits[0].Doc.Kind != "Provider" {
		t.Fatalf("provider search = %+v", hits)
	}
	if hits := ix.Find(FindQuery{Q: "差异报告", RequireContentMatch: true, K: 5}); len(hits) != 1 || hits[0].Doc.Kind != "Report" {
		t.Fatalf("report search = %+v", hits)
	}
	if hits := ix.Find(FindQuery{Q: "github", Tags: []string{"kind:Provider"}, K: 5}); len(hits) == 0 || hits[0].Doc.Kind != "Provider" || hits[0].Doc.Name != "gh" {
		t.Fatalf("provider tag search = %+v", hits)
	}
	if hits := ix.Find(FindQuery{Q: "report", Tags: []string{"report:diffreport"}, K: 5}); len(hits) == 0 || hits[0].Doc.Kind != "Report" {
		t.Fatalf("report tag search = %+v", hits)
	}
}

func TestFindVisibleFilterExcludesScopedEntries(t *testing.T) {
	ix := New(nil, nil)
	ix.PutDoc(&Doc{Kind: "Provider", Scope: "global", Name: "gh", Keywords: Tokenize("github"), Tags: []Tag{{Tag: "Provider", TagType: "kind"}}})
	hits := ix.Find(FindQuery{Q: "github", K: 5, Visible: func(d Doc) bool { return d.Kind != "Provider" }})
	if len(hits) != 0 {
		t.Fatalf("visible filter ignored: %+v", hits)
	}
}
