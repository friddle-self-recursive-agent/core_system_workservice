package main

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/secretstore"
)

type proposalDocsFixture struct {
	apiserver.DesignDocs
	repos map[string]map[string]*docrepo.Doc
}

func (f *proposalDocsFixture) Read(repo, path string) (*docrepo.Doc, error) {
	docs, ok := f.repos[repo]
	if !ok {
		return nil, docrepo.ErrNoRepo
	}
	if doc, ok := docs[path]; ok {
		return doc, nil
	}
	return nil, docrepo.ErrNotFound
}

type proposalRepo struct {
	workerMemoryStore
	objects map[string]*repository.Object
}

func (r *proposalRepo) Get(ctx context.Context, kind, scope, name string) (*repository.Object, error) {
	if o, ok := r.objects[kind+"/"+scope+"/"+name]; ok {
		return o, nil
	}
	return nil, repository.ErrNotFound
}

func newProposalRuntime(t *testing.T, docs *proposalDocsFixture, repo *proposalRepo, secrets workSecretStore) *connectorAgentRuntime {
	t.Helper()
	var source apiserver.DesignDocs = docs
	ptr := new(atomic.Pointer[apiserver.DesignDocs])
	ptr.Store(&source)
	lib, err := workcontext.New(nil, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	return &connectorAgentRuntime{
		repo: repo, drafts: draft.NewStore(nil), library: lib,
		workDocs: ptr, secrets: secrets,
	}
}

func TestWorkS3ProviderDocumentSecretsProposals(t *testing.T) {
	store, err := secretstore.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	docs := &proposalDocsFixture{repos: map[string]map[string]*docrepo.Doc{
		"public": {"systems/demo/docs/design.md": {Repo: "public", Path: "systems/demo/docs/design.md", Sha: "base", ContentStr: "---\ndocType: Desc\n---\n# Demo\n"}},
	}}
	repo := &proposalRepo{objects: map[string]*repository.Object{}}
	r := newProposalRuntime(t, docs, repo, store)
	run := workflow.RunRecord{Run: 77, WorkflowScope: "demo", Involved: "ChangePlan/demo/change-1"}
	p := &workcontext.Pack{Key: "plan", Sources: map[string]workcontext.Source{
		"DesignDoc/public/systems/demo/docs/design.md": {RawHash: workcontext.Hash("---\ndocType: Desc\n---\n# Demo\n"), Body: "---\ndocType: Desc\n---\n# Demo\n"},
	}}
	const secretValue = "P@ssw0rd-123456"
	rawResponse := `{
		"verdict":"done",
		"contextFeedback":{
			"handoff":"installed authentik with secret __SECRET_VALUE__",
			"secretProposals":[
				{"name":"demo-authentik-client-secret","generate":true,"length":32},
				{"name":"demo-db-password","value":"__SECRET_VALUE__"}
			],
			"providerProposals":[{
				"name":"demo-authentik",
				"action":"create",
				"reason":"Installed Authentik on the development host",
				"spec":{
					"kind":"generic",
					"endpoint":"https://auth.demo.test",
					"auth":{"scheme":"bearer","secret":{"source":"secret:demo-authentik-client-secret"}},
					"config":{"baseUrl":"https://auth.demo.test","issuer":"https://auth.demo.test/application/o/demo/"}
				}
			}],
			"documentProposals":[{
				"repo":"public",
				"path":"systems/demo/docs/providers.md",
				"docType":"SkillDoc",
				"title":"Provider 接入说明",
				"summary":"Authentik 连接与密钥引用",
				"body":"## 接入\n使用 Provider/global/demo-authentik，凭据引用 secret:demo-authentik-client-secret。",
				"reason":"记录自建 Authentik 的接入方式",
				"tags":["topic:auth","topic:provider"],
				"providerRefs":["Provider/global/demo-authentik"],
				"environments":["dev"]
			}]
		}
	}`
	rawResponse = strings.ReplaceAll(rawResponse, "__SECRET_VALUE__", secretValue)
	var receipt connectorAgentReceipt
	if err := json.Unmarshal([]byte(`{"sessionId":"sess-1","status":"completed","decision":"advance","summary":`+mustJSON(t, rawResponse)+`,"messages":[`+mustJSON(t, rawResponse)+`]}`), &receipt); err != nil {
		t.Fatal(err)
	}
	reply := []byte(`{"sessionId":"sess-1","status":"completed","decision":"advance","summary":` + mustJSON(t, rawResponse) + `,"messages":[` + mustJSON(t, rawResponse) + `]}`)
	response := rawResponse
	secrets := sanitizeConnectorReceiptSecrets(&receipt, &reply, &response)
	if strings.Contains(response, secretValue) || strings.Contains(string(reply), secretValue) || strings.Contains(receipt.Summary, secretValue) || strings.Contains(strings.Join(receipt.Messages, ""), secretValue) {
		t.Fatal("plaintext secret leaked into sanitized worker receipt")
	}
	if len(secrets) != 2 || secrets[1].Name != "demo-db-password" || secrets[1].Value != secretValue {
		t.Fatalf("extracted secret proposals %+v", secrets)
	}
	r.recordContext(run, workflow.NodeView{Name: "deploy"}, p, nil, response, "advance", false, secrets...)

	providerDraft, err := r.drafts.Get("Provider", "global", "demo-authentik")
	if err != nil {
		t.Fatalf("provider draft missing: %v", err)
	}
	providerYAML := string(providerDraft.Content)
	for _, want := range []string{"kind: Provider", "name: demo-authentik", "scope: global", "secret:demo-authentik-client-secret", "https://auth.demo.test"} {
		if !strings.Contains(providerYAML, want) {
			t.Fatalf("provider draft missing %q:\n%s", want, providerYAML)
		}
	}
	if providerDraft.BaseRV != 0 || providerDraft.FieldManager != "work-context:proposal" || providerDraft.ReasonRef != "run/77" {
		t.Fatalf("provider draft metadata %+v", providerDraft)
	}
	if strings.Contains(providerYAML, secretValue) {
		t.Fatal("provider draft contains plaintext secret")
	}
	docDraft, err := r.drafts.Get("DesignDoc", "public", "systems/demo/docs/providers.md")
	if err != nil {
		t.Fatalf("document creation draft missing: %v", err)
	}
	docText := string(docDraft.Content)
	for _, want := range []string{"docType: SkillDoc", "providerRef: Provider/global/demo-authentik", "environments:", "- dev", "title: Provider 接入说明", "system: demo", "topic:auth", "## 接入", "Provider/global/demo-authentik"} {
		if !strings.Contains(docText, want) {
			t.Fatalf("document draft missing %q:\n%s", want, docText)
		}
	}
	if docDraft.BaseSHA != "" || docDraft.BaseRV != 0 {
		t.Fatalf("new document draft should be a create: %+v", docDraft)
	}
	rows, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, row := range rows {
		names[row.Name] = true
	}
	if !names["demo-authentik-client-secret"] || !names["demo-db-password"] {
		t.Fatalf("secrets not stored: %+v", rows)
	}
	if got, err := store.ResolveForSystem("secret:demo-db-password", "demo"); err != nil || got != secretValue {
		t.Fatalf("explicit secret not stored: %q err=%v", got, err)
	}
	generated, err := store.ResolveForSystem("secret:demo-authentik-client-secret", "demo")
	if err != nil || len(generated) < 32 {
		t.Fatalf("generated secret missing or short: %q err=%v", generated, err)
	}
	// Re-submitting the identical feedback is idempotent for staged drafts and
	// generated secrets does not rotate an existing value.
	r.recordContext(run, workflow.NodeView{Name: "deploy"}, p, nil, response, "advance", false,
		[]secretProposal{{Name: "demo-authentik-client-secret", Generate: true, Length: 32}}...)
	again, err := store.ResolveForSystem("secret:demo-authentik-client-secret", "demo")
	if err != nil || again != generated {
		t.Fatal("generated secret rotated on repeated feedback")
	}
	if d2, err := r.drafts.Get("Provider", "global", "demo-authentik"); err != nil || string(d2.Content) != providerYAML {
		t.Fatalf("identical provider proposal was not idempotent: %v", err)
	}
}

func TestWorkFencedSecretSanitization(t *testing.T) {
	fenced := "```json\n{\"verdict\":\"done\",\"contextFeedback\":{\"secretProposals\":[{\"name\":\"fenced-secret\",\"value\":\"very-secret-value-123\"}]}}\n```"
	clean, proposals := sanitizeWorkFeedbackSecrets(fenced)
	if strings.Contains(clean, "very-secret-value-123") {
		t.Fatal("fenced secret value leaked")
	}
	if len(proposals) != 1 || proposals[0].Value != "very-secret-value-123" {
		t.Fatalf("fenced proposal not extracted: %+v", proposals)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(clean), &parsed); err != nil {
		t.Fatalf("sanitized fenced response is not JSON: %v", err)
	}
}

func TestWorkS3ProposalValidation(t *testing.T) {
	store, err := secretstore.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.SetForSystem("existing-secret", "existing-value", "demo"); err != nil {
		t.Fatal(err)
	}
	docs := &proposalDocsFixture{repos: map[string]map[string]*docrepo.Doc{
		"public": {
			"systems/demo/docs/design.md": {Repo: "public", Path: "systems/demo/docs/design.md", Sha: "base", ContentStr: "# Demo\n"},
		},
	}}
	repo := &proposalRepo{objects: map[string]*repository.Object{
		"Provider/global/demo-existing": {Kind: "Provider", Scope: "global", Name: "demo-existing", ResourceVersion: 4, Content: []byte("apiVersion: core/v1\nkind: Provider\nmetadata: {name: demo-existing, scope: global}\nspec: {kind: generic}\n")},
	}}
	r := newProposalRuntime(t, docs, repo, store)
	run := workflow.RunRecord{Run: 88, WorkflowScope: "demo", Involved: "ChangePlan/demo/change-2"}
	p := &workcontext.Pack{Key: "plan"}

	if err := r.proposeProvider(run, providerProposal{Name: "missing-secret-ref", Action: "create", Reason: "x", Spec: map[string]any{
		"kind": "generic", "auth": map[string]any{"secret": map[string]any{"source": "secret:not-in-store"}},
	}}, map[string]bool{"existing-secret": true}, nil); err == nil {
		t.Fatal("provider referencing an unknown secret was accepted")
	}
	if err := r.proposeProvider(run, providerProposal{Name: "plaintext-auth", Action: "create", Reason: "x", Spec: map[string]any{
		"kind": "generic", "auth": map[string]any{"secret": map[string]any{"source": "plain-password"}},
	}}, map[string]bool{"existing-secret": true}, nil); err == nil {
		t.Fatal("provider with plaintext auth source was accepted")
	}
	if err := r.proposeProvider(run, providerProposal{Name: "bad-kind", Action: "create", Reason: "x", Spec: map[string]any{"kind": "not-a-kind"}}, map[string]bool{}, nil); err == nil {
		t.Fatal("provider with invalid kind was accepted")
	}
	if err := r.proposeProvider(run, providerProposal{Name: "demo-existing", Action: "create", Reason: "x", Spec: map[string]any{"kind": "generic"}}, map[string]bool{}, nil); err == nil {
		t.Fatal("create of existing provider was accepted")
	}
	if err := r.proposeProvider(run, providerProposal{Name: "demo-existing", Action: "update", Reason: "add provider config", Spec: map[string]any{
		"kind": "generic", "config": map[string]any{"baseUrl": "https://example.test"},
	}}, map[string]bool{"existing-secret": true}, nil); err != nil {
		t.Fatalf("valid provider update rejected: %v", err)
	}
	updated, err := r.drafts.Get("Provider", "global", "demo-existing")
	if err != nil || updated.BaseRV != 4 || !strings.Contains(string(updated.Content), "https://example.test") {
		t.Fatalf("provider update draft %+v err=%v", updated, err)
	}
	if err := r.proposeProvider(run, providerProposal{Name: "demo-new", Action: "update", Reason: "x", Spec: map[string]any{"kind": "generic"}}, map[string]bool{}, nil); err == nil {
		t.Fatal("update of missing provider was accepted")
	}
	if err := r.proposeDocument(run, p, documentProposal{
		Repo: "public", Path: "systems/other/docs/x.md", DocType: "ReferenceDoc", Title: "x", Body: "body", Reason: "x",
	}, nil); err == nil {
		t.Fatal("document outside the current system was accepted")
	}
	if err := r.proposeDocument(run, p, documentProposal{
		Repo: "public", Path: "systems/demo/docs/design.md", DocType: "ReferenceDoc", Title: "x", Body: "body", Reason: "x",
	}, nil); err == nil {
		t.Fatal("overwriting an existing document as a creation was accepted")
	}
	if err := r.proposeDocument(run, p, documentProposal{
		Repo: "public", Path: "systems/demo/docs/new.md", DocType: "ReferenceDoc", Title: "x", Body: "body", Reason: "x",
	}, nil); err != nil {
		t.Fatalf("valid document creation rejected: %v", err)
	}
	if _, err := r.drafts.Get("DesignDoc", "public", "systems/demo/docs/new.md"); err != nil {
		t.Fatal("new document draft missing", err)
	}
}

func mustJSON(t *testing.T, s string) string {
	t.Helper()
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestWorkSecretProposalRules(t *testing.T) {
	store, err := secretstore.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	repo := &proposalRepo{objects: map[string]*repository.Object{}}
	docs := &proposalDocsFixture{repos: map[string]map[string]*docrepo.Doc{}}
	r := newProposalRuntime(t, docs, repo, store)
	run := workflow.RunRecord{Run: 9, WorkflowScope: "demo"}
	out := r.applyWorkSecrets(run, []secretProposal{
		{Name: "generated-key", Generate: true},
		{Name: "bad name"},
		{Name: "short-key", Value: "short"},
		{Name: "external-key", Value: "long-enough-secret"},
		{Name: "other-system", System: "other", Value: "long-enough-secret"},
		{Name: "same-system", System: "demo", Value: "long-enough-secret"},
	})
	if out.written != 3 || out.rejected != 3 || len(out.values) != 3 {
		t.Fatalf("unexpected secret outcome %+v", out)
	}
	if _, err := store.ResolveForSystem("secret:generated-key", "demo"); err != nil {
		t.Fatal("generated key missing", err)
	}
	if _, err := store.ResolveForSystem("secret:external-key", "demo"); err != nil {
		t.Fatal("external key missing", err)
	}
	if _, err := store.ResolveForSystem("secret:same-system", "demo"); err != nil {
		t.Fatal("same-system key missing", err)
	}
}
