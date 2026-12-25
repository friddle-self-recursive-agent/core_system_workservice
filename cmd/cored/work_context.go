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

const contextFeedbackFormat = "In the result JSON report useful source and implementation feedback under contextFeedback: {handoff: short progress and next step, citations: [exact ref], cacheIssues: [exact ref], documentIssues: [{ref: exact DesignDoc ref, before: unique source passage, after: proposed replacement, reason: evidence}]}. Report a stale or misleading derived view under cacheIssues. Report errors in the source under documentIssues for review. For a feature not adequately documented, submit contextFeedback.descProposals: [{ref: exact existing same-system Desc ref, feature: short name, description: user-visible behavior, reason: verification evidence, codeRefs: [{path: repo-relative path also in filesTouched, symbol: function or component}], metadata: {tags: [topic:keyword]}}]. Proposals require review, do not edit design sources. Never include secrets."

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
	next := strings.Replace(doc.ContentStr, issue.Before, issue.After, 1)
	if strings.TrimSpace(next) == "" {
		return errors.New("empty document")
	}
	return r.stageContextProposal(run, repo, path, doc, next, issue.Reason)
}

func (r *connectorAgentRuntime) stageContextProposal(run workflow.RunRecord, repo, path string, doc *docrepo.Doc, next, reason string) error {
	d := &draft.Draft{Kind: docrepo.DraftKind, Scope: repo, Name: path, BaseSHA: doc.Sha, Content: []byte(next),
		FieldManager: "work-context:proposal", ReasonRef: fmt.Sprintf("run/%d", run.Run),
		Anchor:  "context/" + workcontext.ID([]string{repo, path, doc.Sha, next}),
		Summary: fmt.Sprintf("运行 #%d 提议修改 %s。%s。请核对原文与证据后审批。", run.Run, "DesignDoc/"+repo+"/"+path, reason)}
	err := r.drafts.PutIfAbsent(d)
	if errors.Is(err, draft.ErrAlreadyStaged) {
		prev, getErr := r.drafts.Get(d.Kind, d.Scope, d.Name)
		if getErr == nil && prev.Anchor == d.Anchor && !prev.Stale() && string(prev.Content) == next {
			return nil
		}
	}
	return err
}

func (r *connectorAgentRuntime) recordContext(run workflow.RunRecord, n workflow.NodeView, p *workcontext.Pack, reads []string, response, decision string, verified bool) {
	if p == nil {
		return
	}
	type feedback struct {
		Handoff                string
		Citations, CacheIssues []string
		DocumentIssues         []documentIssue
		DescProposals          []descProposal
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
	var rejected int
	for i, issue := range fb.DocumentIssues {
		if i >= 8 {
			rejected += len(fb.DocumentIssues) - i
			break
		}
		if err := r.proposeContext(run, p, issue); err != nil {
			rejected++
			continue
		}
		rec.Proposals = append(rec.Proposals, issue.Ref)
	}
	features := 0
	for i, issue := range fb.DescProposals {
		if i+len(fb.DocumentIssues) >= 8 {
			rejected += len(fb.DescProposals) - i
			break
		}
		if err := r.proposeDesc(run, p, issue, data.FilesTouched); err != nil {
			rejected++
			continue
		}
		features++
		rec.Proposals = append(rec.Proposals, issue.Ref)
	}
	err := r.library.Complete(p, rec)
	if r.ops != nil && r.ops.runs != nil {
		note := fmt.Sprintf("反馈%s，展开 %d，引用 %d，设计提案 %d（含功能与代码 %d），提案冲突或无效 %d", state, len(reads), len(rec.Citations), len(rec.Proposals), features, rejected)
		if err != nil {
			note += "，缓存写回失败"
		}
		r.ops.runs.AppendHistory(run.Run, "work-context", note)
	}
}
