package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

func TestChatSearchOwnerBeforeIncidentalMention(t *testing.T) {
	ix := contextidx.New(nil, nil)
	for _, owner := range []string{"alpha", "beta", "suite-editor"} {
		for _, file := range []string{"archive.md", "design.md"} {
			body := "---\nsystem: " + owner + "\n---\n# Editor 系统设计\n"
			ix.UpsertDesignDoc("design", "systems/"+owner+"/docs/"+file, []byte(body))
		}
	}
	ix.PutDoc(&contextidx.Doc{Kind: "Agent", Scope: "global", Name: "unrelated", Title: "Unrelated"})
	tools := &coredChatTools{index: ix}
	for q, want := range map[string]int{"editor": 1, "EDITOR 系统设计": 1, "unmentionedrepository": 0} {
		raw := tools.contextFind(map[string]any{"q": q, "k": float64(1)})
		var reply struct{ Hits []struct{ Name string } }
		if err := json.Unmarshal([]byte(raw), &reply); err != nil || len(reply.Hits) != want ||
			want > 0 && reply.Hits[0].Name != "systems/suite-editor/docs/design.md" {
			t.Errorf("%s => %s", q, raw)
		}
	}
}

func TestChatSearchCoversProviderReportAndSession(t *testing.T) {
	ix := contextidx.New(nil, nil)
	ix.PutDoc(contextidx.ParseDoc(&repository.Object{Kind: "Provider", Scope: "global", Name: "gh", Content: []byte(
		"apiVersion: core/v1\nkind: Provider\nmetadata: {name: gh, scope: global}\nspec: {kind: generic, endpoint: https://api.github.com, connector: ConnectorOps/global/connectops-gh, config: {api: github}}\n")}))
	ix.PutDoc(contextidx.ParseDoc(&repository.Object{Kind: "Report", Scope: "global", Name: "diff-abc", Content: []byte(
		"apiVersion: core/v1\nkind: Report\nmetadata: {scope: global, name: diff-abc}\nspec: {type: DiffReport, system: drama-web, target: DesignDoc/friddle/systems/drama-web/docs/design.md, summary: 更新设计文档并生成差异报告}\n")}))
	ix.PutDoc(&contextidx.Doc{Kind: "ChatSession", Scope: "chat", Name: "sc-1", Title: "查询 GitHub 配置",
		Keywords: contextidx.Tokenize("查询 github 配置 provider")})
	tools := &coredChatTools{index: ix}

	provider := tools.contextFind(map[string]any{"q": "github", "k": float64(5)})
	for _, want := range []string{`"kind":"Provider"`, `"kind:Provider"`, `"ConnectorOps/global/connectops-gh"`, `"kind":"ChatSession"`} {
		if !strings.Contains(provider, want) {
			t.Fatalf("provider/session search missing %s: %s", want, provider)
		}
	}
	report := tools.contextFind(map[string]any{"q": "差异报告", "k": float64(5)})
	for _, want := range []string{`"kind":"Report"`, `"report:diffreport"`, `"DesignDoc/friddle/systems/drama-web/docs/design.md"`, `"DiffReport"`} {
		if !strings.Contains(report, want) {
			t.Fatalf("report search missing %s: %s", want, report)
		}
	}
}
