package main

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type contextDocFixture struct {
	apiserver.DesignDocs
	doc docrepo.Doc
}

func (s *contextDocFixture) Read(repo, path string) (*docrepo.Doc, error) { return &s.doc, nil }
func TestWorkerContextReconciliation(t *testing.T) {
	const ref = "DesignDoc/sample/systems/demo/docs/a.md"
	ctx := context.Background()
	e, err := sessionpolicy.Resolve(ctx, nil, "demo", "WorkScheme/global/default", nil)
	if err != nil {
		t.Fatal(err)
	}
	e.Plan.Template = workcontext.Template{Parts: []workcontext.Part{{Name: "ui", Slots: []workcontext.Slot{{Ref: ref, View: "index"}}}}}
	src := &contextDocFixture{doc: docrepo.Doc{ContentStr: "## Page\nold text\n" + strings.Repeat("large", workcontext.MaxCharacters/len("large")+1), Sha: "blob1"}}
	var ds apiserver.DesignDocs = src
	ptr := &atomic.Pointer[apiserver.DesignDocs]{}
	ptr.Store(&ds)
	store := &workerMemoryStore{}
	ix := contextidx.New(nil, nil)
	r := &connectorAgentRuntime{repo: store, library: newWorkLibrary(store, ix), workDocs: ptr, drafts: draft.NewStore(nil)}
	n := workflow.NodeView{Name: "dev", AgentWorkRef: e.Ref, AgentRef: "Agent/global/dsh", RefDocs: []string{ref}}
	run := workflow.RunRecord{Run: 1, WorkflowScope: "global", Workflow: "develop", Involved: "ChangePlan/demo/a", Delivery: &delivery.Assignment{Unit: delivery.Unit{Name: "web", Repo: "sample", WritePaths: []string{"web"}}, Stage: "development", Bindings: delivery.Bindings{Documents: map[string]string{ref: workcontext.Hash(src.doc.ContentStr)}}}}
	assemble := func() (string, *workcontext.Pack, string) {
		in := map[string]any{}
		key, _, err := r.workerContext(ctx, run, n, e, in)
		if err != nil {
			t.Fatal(err)
		}
		w := in["work"].(map[string]any)
		raw, _ := json.Marshal(in)
		if strings.Contains(string(raw), "largelarge") {
			t.Fatal("source leaked into prompt")
		}
		return key, w["contextPack"].(*workcontext.Pack), w["memory"].(string)
	}
	key, p, _ := assemble()
	if key == "" || p.References[ref] != "## Page" {
		t.Fatal("no partition or full body leaked")
	}
	feedback := `{"verdict":"done","lessons":["tested"],"contextFeedback":{"handoff":"review next","citations":["` + ref + `"],"cacheIssues":["` + ref + `"],"documentIssues":[{"ref":"` + ref + `","before":"old text","after":"new text","reason":"inconsistent with test"}]}}`
	r.recordContext(run, n, p, []string{ref}, feedback, "advance", false)
	r.writeExperience(ctx, run, n, e, key, connectorAgentReceipt{SessionID: "ok"}, feedback, false)
	d, err := r.drafts.Get(docrepo.DraftKind, "sample", "systems/demo/docs/a.md")
	if err != nil || d.BaseSHA != "blob1" || !strings.Contains(string(d.Content), "new text") || !strings.Contains(src.doc.ContentStr, "old text") {
		t.Fatal("proposal missing or source mutated", err)
	}
	r.recordContext(run, n, p, nil, strings.ReplaceAll(feedback, "new text", "another edit"), "advance", false)
	d, _ = r.drafts.Get(docrepo.DraftKind, "sample", "systems/demo/docs/a.md")
	if strings.Contains(string(d.Content), "another edit") {
		t.Fatal("overwrote draft")
	}
	run.Run = 2
	run.Involved = "ChangePlan/demo/b"
	otherPlan, fresh, untrusted := assemble()
	if otherPlan == key || fresh.Previous != nil || untrusted != "" {
		t.Fatal("unrelated plan inherited previous work")
	}
	run.Involved = "ChangePlan/demo/a"
	key2, next, memory := assemble()
	if key != key2 || next.Previous == nil || next.Previous.Handoff != "review next" || !strings.Contains(memory, "tested") {
		t.Fatalf("handoff missing %v %s", next.Previous, memory)
	}
	run.Delivery.Unit.WritePaths = []string{"other"}
	other, q, m := assemble()
	if key == other || q.Previous != nil || m != "" {
		t.Fatal("scope leaked")
	}
	run.Delivery.Unit.WritePaths = []string{"web"}
	src.doc.Sha = "blob2"
	src.doc.ContentStr = "## New\nnew text"
	ix.UpsertDesignDoc("sample", "systems/demo/docs/a.md", []byte(src.doc.ContentStr))
	if _, _, err = r.workerContext(ctx, run, n, e, map[string]any{}); err == nil {
		t.Fatal("changed frozen document permitted")
	}
	if err := r.proposeContext(run, p, documentIssue{ref, "old text", "bad", "stale"}); err == nil {
		t.Fatal("stale draft accepted")
	}
	run.Delivery.Bindings.Documents[ref] = workcontext.Hash(src.doc.ContentStr)
	_, q, m = assemble()
	if q.References[ref] != "## New" || len(q.Changes) != 1 || m != "" {
		t.Fatal("stale derived context")
	}
	run.Delivery = nil
	if k, _ := workIdentity(run, n); k != "" {
		t.Fatal("unknown repository got shared memory")
	}
	t.Log("ChangePlan/WorkScheme → compressed ContextPack → record → new run. Scope isolation, pending DesignDoc proposal, conflict preservation and digest mismatch checked")
}

func TestWorkerContextTemplateBinding(t *testing.T) {
	fixture := workFixture{
		"WorkScheme/sample/dev": `{type: agentwork, prompt: build, refDocs: [DesignDoc/demo/systems/a/docs/ui.md], contextTemplate: {budgetBytes: 1024, remote: true, syncctx: true, parts: [{name: page, stage: development, slots: [{ref: DesignDoc/demo/systems/a/docs/ui.md, view: index, selector: W02}]}]}, stages: {s1: {action: assemble, label: a, outputs: [pack]}, s2: {action: execute, label: b, outputs: [result]}, s3: {action: record, label: c, outputs: [memo]}}}`,
	}
	e, err := sessionpolicy.Resolve(context.Background(), fixture, "sample", "WorkScheme/sample/dev", nil)
	if err != nil || !e.Plan.Template.Remote || !e.Plan.Template.SyncCtx || !e.Plan.Template.DirectoryEnabled() || e.Plan.Template.Budget != 1024 || len(e.Plan.Template.Parts) != 1 || e.Plan.Template.Parts[0].Slots[0].Selector != "W02" {
		t.Fatal("template lost in policy resolution", err)
	}
	fixture["WorkScheme/sample/dev"] = strings.Replace(fixture["WorkScheme/sample/dev"], "ref: DesignDoc/demo/", "ref: DesignDoc/other/", 1)
	if _, err := sessionpolicy.Resolve(context.Background(), fixture, "sample", "WorkScheme/sample/dev", nil); err == nil {
		t.Fatal("undeclared target accepted")
	}
}

func TestBuiltinSessionReachesWorker(t *testing.T) {
	ctx := t.Context()
	f := workFixture{"Agent/global/codex": "{runtime: codex, defaultProvider: Provider/global/codex}", "Provider/global/codex": "{connector: ConnectorOps/global/codex}", "ConnectorOps/global/codex": "{mode: cli, ops: [codex-exec]}"}
	n := workflow.NodeView{Name: "review", Unit: "agent", AgentRef: "Agent/global/codex", AgentWorkRef: sessionpolicy.DefaultWork}
	e, err := resolveWorker(ctx, f, "team", &n)
	if err != nil {
		t.Fatal(err)
	}
	docs := apiserver.WithBundledDesignDocs(nil)
	ptr := new(atomic.Pointer[apiserver.DesignDocs])
	ptr.Store(&docs)
	r := &connectorAgentRuntime{repo: &workerMemoryStore{}, workDocs: ptr}
	inputs := map[string]any{}
	if _, _, err = r.workerContext(ctx, workflow.RunRecord{Run: 1, WorkflowScope: "team"}, n, e, inputs); err != nil {
		t.Fatal(err)
	}
	pack := inputs["work"].(map[string]any)["contextPack"].(*workcontext.Pack)
	if len(pack.Manifest) != 3 {
		t.Fatal(pack.Manifest)
	}
	for _, file := range []string{"rule", "session-context", "workflow"} {
		if pack.References["DesignDoc/cored-builtin/concepts/"+file+".md"] == "" {
			t.Fatal(file)
		}
	}
	for _, file := range []string{"agentworkscheme", "sessionscheme", "chatmodescheme", "memorymode"} {
		if _, err := docs.Read("cored-builtin", "concepts/"+file+".md"); err != nil {
			t.Fatal(file, err)
		}
	}
}

func TestAgentStructuredOutputsAndHistory(t *testing.T) {
	n := workflow.NodeView{Name: "review", Phase: "Review", Unit: "agent", AgentWorkRef: sessionpolicy.DefaultWork, Outputs: []string{"result", "findings", "report"}, ContextPreviousRound: true}
	raw, err := connectorAgentOutputs(n.Outputs, []byte(`{"status":"completed"}`), `{"findings":["issue"],"report":{"count":1}}`, "advance", true)
	if err != nil {
		t.Fatal(err)
	}
	run := workflow.RunRecord{Phase: n.Phase, LLMSnapshots: []workflow.LLMSnapshot{{Node: "review", AgentReply: "mine"}, {Node: "other", AgentReply: "foreign"}}}
	arts, err := executionOutputArtifacts(run, n, raw)
	if err != nil || len(arts) != 3 {
		t.Fatal(err, arts)
	}
	run.NodeArtifacts = arts
	if string(nodeExecutionOutput(run, "review.report")) != `{"count":1}` {
		t.Fatal(arts)
	}
	if v := workflowAgentInputs(run, n, nil)["previousRound"].(map[string]any); v["reply"] != "mine" {
		t.Fatal(v)
	}
}

func TestWorkDescFeedbackIsOnlyAReviewableDraft(t *testing.T) {
	const ref = "DesignDoc/public/systems/shop/docs/design.md"
	const content = "---\ndocType: Desc\ntitle: 商店\nmetadata:\n  tags: [topic:existing]\n  refs: [{type: code, id: 'code:shop/old.go#Previous'}]\n---\n# Shop\nExisting description.\n"
	src := workcontext.Source{Revision: "base1", Body: content, RawHash: workcontext.Hash(content)}
	doc := &contextDocFixture{doc: docrepo.Doc{ContentStr: content, Sha: src.Revision}}
	var source apiserver.DesignDocs = doc
	ptr := new(atomic.Pointer[apiserver.DesignDocs])
	ptr.Store(&source)
	lib, _ := workcontext.New(nil, func(err error) { t.Error(err) })
	r := connectorAgentRuntime{workDocs: ptr, drafts: draft.NewStore(nil), library: lib}
	run := workflow.RunRecord{Run: 123, WorkflowScope: "shop", Involved: "ChangePlan/shop/a", PlanInputs: &delivery.Bindings{Documents: map[string]string{ref: src.RawHash}}}
	pack, err := lib.Assemble(workcontext.Template{Sync: true}, "development", "plan", []string{ref}, nil, map[string]workcontext.Source{ref: src})
	if err != nil {
		t.Fatal(err)
	}
	const response = `{"verdict":"done","filesTouched":["web/items.js"],"contextFeedback":{"citations":["DesignDoc/public/systems/shop/docs/design.md"],"descProposals":[{"ref":"DesignDoc/public/systems/shop/docs/design.md","feature":"购物清单","description":"选择商品后进入明细","reason":"Case 32","codeRefs":[{"path":"web/items.js","symbol":"OpenBasket"}],"metadata":{"tags":["topic:basket","topic:existing"]}}]}}`
	r.recordContext(run, workflow.NodeView{Name: "dev"}, pack, nil, response, "advance", false)
	d, err := r.drafts.Get(docrepo.DraftKind, "public", "systems/shop/docs/design.md")
	if err != nil || d == nil || d.BaseSHA != "base1" || d.ReasonRef != "run/123" || doc.doc.ContentStr != content {
		t.Fatal("expected draft only", err)
	}
	next := string(d.Content)
	for _, word := range []string{"code:shop/web/items.js#OpenBasket", "code:shop/old.go#Previous", "topic:basket", "选择商品后进入明细", "Existing description."} {
		if !strings.Contains(next, word) {
			t.Fatalf("lost %s in %s", word, next)
		}
	}
	if strings.Count(next, "topic:existing") != 1 {
		t.Fatal("duplicate tag")
	}
	var body struct {
		ContextFeedback struct{ DescProposals []descProposal }
	}
	if err = json.Unmarshal([]byte(response), &body); err != nil {
		t.Fatal(err)
	}
	issue := body.ContextFeedback.DescProposals[0]
	if err = r.proposeDesc(run, pack, issue, nil); err == nil {
		t.Fatal("unreported path")
	}
	if err = r.proposeDesc(run, pack, issue, []string{"web/items.js"}); err != nil {
		t.Fatal("not idempotent", err)
	}
	issue.Feature = "另一个提案"
	if err = r.proposeDesc(run, pack, issue, []string{"web/items.js"}); err == nil {
		t.Fatal("overwrote draft")
	}
	doc.doc.Sha = "updated"
	if err = r.proposeDesc(run, pack, issue, []string{"web/items.js"}); err == nil {
		t.Fatal("accepted stale source")
	}
}
