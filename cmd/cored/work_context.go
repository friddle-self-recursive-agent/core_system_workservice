package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const contextFeedbackFormat = `In the result JSON report useful source and implementation feedback under contextFeedback: {handoff: short progress and next step, citations: [exact ref], cacheIssues: [exact ref], documentIssues: [{ref: exact DesignDoc ref, before: exact complete sentence, whole line, or paragraph from the source (include leading/trailing context and punctuation; never a partial phrase that leaves sentence fragments), after: complete replacement preserving markdown, list, table and frontmatter structure, reason: evidence}], descProposals: [{ref: exact existing same-system Desc ref, feature: short name, description: user-visible behavior, reason: verification evidence, codeRefs: [{path: repo-relative path also in filesTouched, symbol: function or component}], metadata: {tags: [topic:keyword]}}], documentProposals: [{repo: design repo name, path: systems/<system>/docs/<name>.md, docType: registered document type, title: short title, summary: short summary, body: markdown body, reason: evidence, tags: [topic:keyword], providerRefs: [Provider/<scope>/<name>], environments: [dev|test|prod]}], providerProposals: [{name: global Provider name, action: create|update, reason: evidence, spec: {kind: Provider kind such as generic|network|machine|llm, connector: ConnectorOps/global/<name>, endpoint: endpoint when needed, auth: {scheme: auth scheme, secret: {source: 'secret:<name>'}, secretRef: 'secret:<name>' when needed}, config: {key: value}}}], secretProposals: [{name: secret store name, system: optional same-system scope, generate: true, length: optional 16-64 bytes, value: only when storing a credential obtained from an installed service, overwrite: false}]}. Every run must finish S3 by checking the documents affected by this run and proposing supplements: use documentIssues to revise an existing document, descProposals to revise an existing same-system Desc, and documentProposals to create a new document. Registered document types: design and acceptance rule documents (Goal, Desc, CodeDesign, DeployDesign, InternalAcceptance, ExternalAcceptance, UIAcceptance) are required targets; SkillDoc records reusable techniques and troubleshooting experience and may reference Provider objects with providerRefs; EnvironmentDoc records environment, access, domain and resource details and may declare environments; NotesDoc records cautions and pitfalls; DevDetailsDoc records build, test, migration and local development details. SkillDoc, EnvironmentDoc, NotesDoc and DevDetailsDoc are reference or auxiliary documents and do not trigger system sync. Reports are runtime evidence, not documents; do not propose a Report as a document. Document edits must not remove or weaken existing design or acceptance requirements (for example versioned migrations, upgrade/restart/revocation read-back, permission or external-delivery constraints) merely to match an incomplete implementation; record such gaps in the report or return blocked. Do not put single-run stop policies or temporary instructions such as "保持blocked" into persistent documents; put run status in handoff or reports instead. Only propose document edits for concrete contradictions, missing contract requirements or real architecture changes found by this run; do not append per-run test evidence, test counts or incremental acceptance clauses to design or acceptance documents (record that evidence in ACCEPTANCE.md and reports). If no real gap exists, propose no document changes. When a workflow installs or wires infrastructure such as MySQL, PostgreSQL or Authentik, submit secretProposals for its credentials and providerProposals for the matching Provider with complete endpoint, config and auth references; reference generated or stored secrets as secret:<name>. Proposals require review and are staged as drafts; do not edit design sources or apply objects directly. Never include secrets in any field except secretProposals.value; that value is stored in the secret store and redacted from records.`

func newWorkLibrary(repo repository.Repository, ix *contextidx.Index) *workcontext.Library {
	warn := func(err error) { fmt.Fprintf(os.Stderr, "cored: context cache: %v\n", err) }
	var lib *workcontext.Library
	if db, ok := repo.(interface {
		WorkContextLibrary(func(error)) (*workcontext.Library, error)
	}); ok {
		var err error
		lib, err = db.WorkContextLibrary(warn)
		if err != nil {
			warn(err)
		}
	}
	if lib == nil {
		lib, _ = workcontext.New(nil, warn)
	}
	if ix != nil {
		ix.OnDesignChange(func(ref string, data []byte) {
			lib.Refresh(ref, workcontext.Source{RawHash: workcontext.Hash(string(data)), Body: workflow.RedactSecrets(string(data))})
		})
	}
	return lib
}

// Trust the assignment, never a repository name extracted from the prompt.
// Plan scope and workflow separate systems sharing one checkout or global work scheme.
func workIdentity(run workflow.RunRecord, n workflow.NodeView) (string, string) {
	if strings.HasPrefix(run.Involved, "ChangePlan/") {
		_, owner, _, err := sessionpolicy.Split(run.Involved)
		a := run.Delivery
		if err != nil || a == nil || strings.TrimSpace(a.Unit.Repo) == "" {
			return "", n.Phase
		}
		paths := slices.Clone(a.Unit.WritePaths)
		slices.Sort(paths)
		return workcontext.ID([]any{owner, run.Workflow, a.Unit.Repo, a.Unit.Name, paths, a.Stage, n.Name}), a.Stage
	}
	if repoKeyOfInvolved(run.Involved) != "" {
		repo, _, _ := strings.Cut(run.Involved, "#")
		return repo, n.Phase
	}
	return "", n.Phase
}

func (r *connectorAgentRuntime) issueContext(ctx context.Context, run workflow.RunRecord, n workflow.NodeView, p *workcontext.Pack) (string, func() []string, error) {
	attempt := workflow.AttemptID(run)
	if r.relay == nil || r.ops == nil || r.ops.runs == nil || attempt == "" || !run.HasReviewedInputs() || !strings.HasPrefix(run.Involved, "ChangePlan/") {
		return "", nil, errors.New("remote context requires an active reviewed ChangePlan attempt")
	}
	// The capability is live only for this call. Recheck current attempt, scope,
	// agent imports, access and deletion before returning a pinned source.
	live := func(c context.Context, ref string) bool {
		current, ok := r.ops.runs.RunOf(run.Run)
		if !ok || ctx.Err() != nil || current.Involved != run.Involved || current.Phase != run.Phase || workflow.AttemptID(current) != attempt || (current.Status != workflow.RunRunning && current.Status != workflow.RunSuspended) {
			return false
		}
		node := n
		if _, err := resolveWorker(c, r.repo, run.WorkScope(), &node); err != nil {
			return false
		}
		if ref == "" {
			return true
		}
		frozen := current.ReviewedInputs()
		src, ok := p.Sources[ref]
		if !ok || frozen == nil || frozen.Documents[ref] != src.RawHash {
			return false
		}
		if rest, ok := strings.CutPrefix(ref, "DesignDoc/"); ok {
			if r.workDocs == nil || r.workDocs.Load() == nil {
				return false
			}
			repo, path, _ := strings.Cut(rest, "/")
			_, err := (*r.workDocs.Load()).Read(repo, path)
			return err == nil
		}
		k, s, name, err := sessionpolicy.Split(ref)
		if err != nil || k != "Rule" && k != schemelib.KindDoc {
			return false
		}
		if k == schemelib.KindDoc {
			if r.access == nil {
				return false
			}
			_, owner, id, _ := sessionpolicy.Split(n.AgentRef)
			agent, err := r.repo.Get(c, schemelib.KindAgent, owner, id)
			if err != nil || !repository.DocumentAllowed(r.access(c, agent), s, "read") {
				return false
			}
		}
		_, err = r.repo.Get(c, k, s, name)
		return err == nil
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(agentCLISessionTimeout)
	}
	return r.relay.Issue(p, deadline, live)
}

type documentIssue struct{ Ref, Before, After, Reason string }

func (r *connectorAgentRuntime) proposeContext(run workflow.RunRecord, p *workcontext.Pack, issue documentIssue) error {
	src, ok := p.Sources[issue.Ref]
	rest, design := strings.CutPrefix(issue.Ref, "DesignDoc/")
	repo, path, valid := strings.Cut(rest, "/")
	if !ok || !design || !valid || src.Revision == "" || docrepo.ValidateDocPath(path) != nil || r.drafts == nil || r.workDocs == nil || r.workDocs.Load() == nil {
		return errors.New("unavailable design target")
	}
	if strings.TrimSpace(issue.Before) == "" || strings.TrimSpace(issue.Reason) == "" || issue.After == issue.Before || len(issue.Before)+len(issue.After) > 8192 || len(issue.Reason) > 1024 || !strings.Contains(src.Body, issue.Before) {
		return errors.New("invalid proposal")
	}
	for _, s := range []string{issue.Before, issue.After, issue.Reason} {
		if workflow.RedactSecrets(s) != s {
			return errors.New("unsafe proposal")
		}
	}
	doc, err := (*r.workDocs.Load()).Read(repo, path)
	if err != nil || doc == nil || doc.Sha != src.Revision || workcontext.Hash(doc.ContentStr) != src.RawHash || strings.Count(doc.ContentStr, issue.Before) != 1 {
		return errors.New("stale or ambiguous design passage")
	}
	idx := strings.Index(doc.ContentStr, issue.Before)
	if idx < 0 {
		return errors.New("stale or ambiguous design passage")
	}
	if err := validateDocumentReplacement(doc.ContentStr, issue.Before, issue.After, idx); err != nil {
		return err
	}
	next := doc.ContentStr[:idx] + issue.After + doc.ContentStr[idx+len(issue.Before):]
	if strings.TrimSpace(next) == "" {
		return errors.New("empty document")
	}
	return r.stageContextProposal(run, repo, path, doc, next, issue.Reason)
}

func (r *connectorAgentRuntime) stageContextProposal(run workflow.RunRecord, repo, path string, doc *docrepo.Doc, next, reason string) error {
	d := &draft.Draft{Kind: docrepo.DraftKind, Scope: repo, Name: path, BaseSHA: doc.Sha, Content: []byte(next),
		FieldManager: "work-context:proposal", ReasonRef: fmt.Sprintf("run/%d", run.Run),
		Anchor:  "context/" + workcontext.ID([]string{repo, path, doc.Sha, next}),
		Summary: fmt.Sprintf("运行 #%d 提议修改 %s。%s。请核对原文与证据后审批。", run.Run, "DesignDoc/"+repo+"/"+path, trimProposalReason(reason))}
	return r.stageWorkDraft(d, run.WorkScope())
}

func (r *connectorAgentRuntime) recordContext(run workflow.RunRecord, n workflow.NodeView, p *workcontext.Pack, reads []string, response, decision string, verified bool, secretValues ...secretProposal) {
	if p == nil {
		return
	}
	type feedback struct {
		Handoff                string
		Citations, CacheIssues []string
		DocumentIssues         []documentIssue
		DescProposals          []descProposal
		DocumentProposals      []documentProposal
		ProviderProposals      []providerProposal
		SecretProposals        []secretProposal
	}
	var data struct {
		Verdict         string
		FilesTouched    []string
		ContextFeedback *feedback
	}
	state := "已提交"
	var fb feedback
	switch {
	case strings.TrimSpace(response) == "":
		state = "无回执"
	case json.Unmarshal([]byte(response), &data) != nil:
		state = "回执格式无效"
	case data.ContextFeedback == nil:
		state = "未提交"
	default:
		fb = *data.ContextFeedback
	}
	if len(fb.Handoff) > 2048 || workflow.RedactSecrets(fb.Handoff) != fb.Handoff {
		fb.Handoff = ""
	}
	if data.Verdict == "blocked" {
		decision = "blocked"
	}
	rec := workcontext.Record{Run: run.Run, Event: workcontext.ID([]any{run.Run, n.Name, workflow.AttemptID(run)}), Outcome: decision, Verified: verified && decision == "advance", Reads: reads, Citations: fb.Citations, Repairs: fb.CacheIssues, Handoff: fb.Handoff, Tags: n.RefTags}
	secretInput := fb.SecretProposals
	if len(secretValues) > 0 {
		secretInput = secretValues
	}
	secretResult := r.applyWorkSecrets(run, secretInput)
	var rejected int
	rejected += secretResult.rejected
	const proposalLimit = 8
	attempted := 0
	docIssues := 0
	for _, issue := range fb.DocumentIssues {
		if attempted >= proposalLimit {
			rejected++
			continue
		}
		attempted++
		if err := r.proposeContext(run, p, issue); err != nil {
			rejected++
			continue
		}
		docIssues++
		rec.Proposals = append(rec.Proposals, issue.Ref)
	}
	features := 0
	for _, issue := range fb.DescProposals {
		if attempted >= proposalLimit {
			rejected++
			continue
		}
		attempted++
		if err := r.proposeDesc(run, p, issue, data.FilesTouched); err != nil {
			rejected++
			continue
		}
		features++
		rec.Proposals = append(rec.Proposals, issue.Ref)
	}
	docCreates := 0
	for _, issue := range fb.DocumentProposals {
		if attempted >= proposalLimit {
			rejected++
			continue
		}
		attempted++
		if err := r.proposeDocument(run, p, issue, secretResult.values); err != nil {
			rejected++
			continue
		}
		docCreates++
		rec.Proposals = append(rec.Proposals, "DesignDoc/"+strings.TrimSpace(issue.Repo)+"/"+strings.TrimSpace(issue.Path))
	}
	providerProps := 0
	for _, issue := range fb.ProviderProposals {
		if attempted >= proposalLimit {
			rejected++
			continue
		}
		attempted++
		if err := r.proposeProvider(run, issue, secretResult.known, secretResult.values); err != nil {
			rejected++
			continue
		}
		providerProps++
		rec.Proposals = append(rec.Proposals, schemelib.KindProvider+"/global/"+strings.TrimSpace(issue.Name))
	}
	err := r.library.Complete(p, rec)
	if r.ops != nil && r.ops.runs != nil {
		note := fmt.Sprintf("反馈%s，展开 %d，引用 %d，修订提案 %d，功能提案 %d，文档创建 %d，Provider %d，密钥写入 %d（复用 %d），提案冲突或无效 %d", state, len(reads), len(rec.Citations), docIssues, features, docCreates, providerProps, secretResult.written, secretResult.reused, rejected)
		if err != nil {
			note += "，缓存写回失败"
		}
		r.ops.runs.AppendHistory(run.Run, "work-context", note)
	}
}
