package apiserver

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"strings"
	"testing"
)

func TestChatTemplateKeepsRulesAndVersion(t *testing.T) {
	const ref = "DesignDoc/demo/docs/spec.md"
	m := sessionchat.Mode{Name: "talk", RefDocs: []string{ref}, RefRules: []string{"Rule/demo/a"}, Template: workcontext.Template{Parts: []workcontext.Part{{Name: "common", Slots: []workcontext.Slot{{Ref: ref, View: "index"}}}}}}
	s := []sessionchat.WorkflowSource{{Ref: ref, Revision: "v2", Text: "# Spec\n" + strings.Repeat("large", 12000)}, {Ref: "Rule/demo/a", Text: "full rule"}}
	if err := applyChatTemplate(nil, m, s); err != nil || s[0].Text != "# Spec" || s[0].Revision != "v2" || s[1].Text != "full rule" {
		t.Fatal(err)
	}
	m.DesignRef = ref
	if applyChatTemplate(nil, m, s) == nil {
		t.Fatal("mode prompt compressed")
	}
}
