package main

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
)

func TestWorkProposalSystemExtraction(t *testing.T) {
	d := &draft.Draft{Kind: "DesignDoc", Scope: "friddle", Name: "systems/drama-web/docs/dev-details.md"}
	if got := workProposalSystem(d, "other"); got != "drama-web" {
		t.Fatalf("system=%q, want drama-web", got)
	}
	other := &draft.Draft{Kind: "DesignDoc", Scope: "friddle", Name: "docs/root.md"}
	if got := workProposalSystem(other, "fallback"); got != "fallback" {
		t.Fatalf("fallback system=%q", got)
	}
}

func TestStageWorkDraftInvokesSelfApproveForWorkContextDesignDoc(t *testing.T) {
	rt := &connectorAgentRuntime{drafts: draft.NewStore(nil)}
	calls := 0
	rt.autoApproveWorkDraft = func(d *draft.Draft, workScope string) {
		calls++
		if d.Kind != "DesignDoc" || workScope != "drama-web" {
			t.Fatalf("callback got %q %q", d.Kind, workScope)
		}
	}
	d := &draft.Draft{Kind: "DesignDoc", Scope: "friddle", Name: "systems/drama-web/docs/x.md",
		Content: []byte("# x\n"), FieldManager: "work-context:proposal", ReasonRef: "run/1"}
	if err := rt.stageWorkDraft(d, "drama-web"); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("self approve calls=%d, want 1", calls)
	}
	// Other draft sources stay untouched.
	other := &draft.Draft{Kind: "DesignDoc", Scope: "friddle", Name: "systems/drama-web/docs/y.md",
		Content: []byte("# y\n"), FieldManager: "console:chat", ReasonRef: "session/x"}
	if err := rt.stageWorkDraft(other, "drama-web"); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("self approve calls after non-proposal draft=%d, want 1", calls)
	}
}
