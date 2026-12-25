package main

import (
	"encoding/json"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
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
