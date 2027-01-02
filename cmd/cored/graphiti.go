package main

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Only the independently configured verification connector can sign off on
// individual lessons. No summary, model tool or report can provide approval.
type lessonApproval struct {
	SupportedRefs []string `json:"supportedRefs,omitempty"`
	Run           int64    `json:"sourceRun"`
	Node          string   `json:"sourceNode"`
	Attempt       string   `json:"sourceAttempt"`
	Criterion     string   `json:"criterion"`
	Hash          string   `json:"lessonSHA256"`
}

var graphDigest = regexp.MustCompile("^[0-9a-f]{64}$")

func graphReceipt(run workflow.RunRecord, n workflow.NodeView, e sessionpolicy.Effective, partition string, p *workcontext.Pack, reads []string, res connectorAgentReceipt, response string, verified bool) *workcontext.AttemptRecord {
	if !e.Memory.Uses(sessionpolicy.GraphitiSource) || !e.Memory.Writeback || p == nil || workflow.AttemptID(run) == "" {
		return nil
	}
	a := &workcontext.AttemptRecord{Run: run.Run, Attempt: workflow.AttemptID(run), Node: n.Name, Plan: run.Involved, Memory: e.MemoryRef, Partition: partition, Session: res.SessionID, Agent: n.AgentRef, At: time.Now().UTC(), Manifest: p.Manifest, Verified: verified}
	var data struct {
		Verdict         string
		Lessons         []string
		ContextFeedback struct{ Citations []string }
	}
	parsed := json.Unmarshal([]byte(workResponse(response, res.Decision)), &data) == nil
	for _, m := range p.Manifest {
		if _, ok := p.Sources[m.Ref]; !ok {
			continue
		}
		if slices.Contains(reads, m.Ref) {
			a.Reads = append(a.Reads, m.Ref)
		}
		if parsed && slices.Contains(data.ContextFeedback.Citations, m.Ref) {
			a.Citations = append(a.Citations, m.Ref)
		}
	}
	d := run.Delivery
	if d == nil {
		return a
	}
	a.Unit, a.Stage, a.Input = d.Unit.Name, d.Stage, d.Digest
	if verified && res.Verification != nil {
		a.Artifact = res.Verification.Revision
	}
	if !parsed || data.Verdict != "done" || verified || d.Stage != schemelib.StageKindDevelopment || !strings.HasPrefix(run.Involved, "ChangePlan/") ||
		res.Status != "completed" || res.Decision != "advance" || res.SessionID == "" || partition == "" || !graphDigest.MatchString(res.ArtifactSHA256) ||
		d.ValidateWriteSet(res.WriteSet) != nil || len(res.WriteSet.Paths) == 0 || !e.Memory.Uses("session_writeback") || e.Memory.MaxLessons < 1 {
		return a
	}
	a.Artifact = res.ArtifactSHA256
	for _, lesson := range data.Lessons {
		lesson = strings.TrimSpace(lesson)
		if lesson != "" && len(lesson) <= 2048 && workflow.RedactSecrets(lesson) == lesson && !slices.Contains(a.Pending, lesson) {
			a.Pending = append(a.Pending, lesson)
		}
		if len(a.Pending) >= min(10, e.Memory.MaxLessons) {
			break
		}
	}
	return a
}

func (r *connectorAgentRuntime) graphitiAttempt(ctx context.Context, run workflow.RunRecord, n workflow.NodeView, e sessionpolicy.Effective, partition string, p *workcontext.Pack, reads []string, res connectorAgentReceipt, response string, verified bool) {
	a := graphReceipt(run, n, e, partition, p, reads, res, response, verified)
	if a == nil || r.ops == nil || r.ops.runs == nil || r.library == nil {
		return
	}
	if err := r.library.SaveAttempt(*a); err != nil {
		r.ops.runs.AppendHistory(run.Run, "graphiti", "装配凭据缺失或冲突，未提升经验")
		return
	}
	if !verified || res.Decision != "advance" || res.Model != "" || !e.Memory.Uses("session_writeback") ||
		res.Verification == nil || len(res.LessonApprovals) == 0 || len(res.LessonApprovals) > 20 || run.Delivery == nil {
		return
	}
	store, ok := r.repo.(repository.SessionConfigStore)
	if !ok {
		return
	}
	kind, scope, name, err := sessionpolicy.Split(run.Involved)
	if err != nil || kind != schemelib.KindChangePlan {
		return
	}
	obj, err := r.repo.Get(ctx, kind, scope, name)
	if err != nil || obj == nil {
		return
	}
	plan, err := lifecycle.ReadPlan(obj)
	if err != nil {
		return
	}
	for _, approval := range res.LessonApprovals {
		candidate := r.library.Attempt(approval.Run, approval.Node, approval.Attempt)
		if candidate == nil {
			continue
		}
		source, ok := r.ops.runs.RunOf(approval.Run)
		if !ok {
			continue
		}
		current, ok := r.ops.runs.RunOf(run.Run)
		if !ok || workflow.AttemptID(current) != a.Attempt {
			continue
		}
		wb, ok := promoteGraphiti(plan, source, current, *candidate, e, approval, res.Verification, time.Now())
		if !ok {
			continue
		}
		latest, err := r.repo.Get(ctx, kind, scope, name)
		if err != nil || latest == nil || latest.ResourceVersion != obj.ResourceVersion {
			return
		}
		review := workcontext.LessonReview{Source: candidate.Run, Node: candidate.Node, Attempt: candidate.Attempt, Verifier: a.Run, VerifierNode: a.Node, VerifierAttempt: a.Attempt, Criterion: approval.Criterion, Lesson: approval.Hash, Proof: workcontext.ID(res.Verification)}
		for _, ref := range candidate.Reads {
			if slices.Contains(candidate.Citations, ref) && slices.Contains(approval.SupportedRefs, ref) && !slices.Contains(review.References, ref) {
				review.References = append(review.References, ref)
			}
		}
		if r.library.SaveReview(wb.Note, review) != nil || store.AppendSessionWriteback(ctx, wb) != nil {
			r.ops.runs.AppendHistory(run.Run, "graphiti", "已核验经验写入失败")
		}
	}
}

// Recheck both ends of the handoff. Partition comes exclusively from the
// earlier server-side assembly, never from the verifier or the model.
func promoteGraphiti(plan lifecycle.Plan, source, current workflow.RunRecord, c workcontext.AttemptRecord, e sessionpolicy.Effective, ap lessonApproval, proof *workflow.ConnectorVerification, now time.Time) (repository.SessionWriteback, bool) {
	var none repository.SessionWriteback
	a, b := source.Delivery, current.Delivery
	if a == nil || b == nil || plan.Delivery == nil || proof == nil || !e.Memory.Uses(sessionpolicy.GraphitiSource) || !e.Memory.Writeback || !e.Memory.Uses("session_writeback") ||
		c.Plan != source.Involved || c.Plan != current.Involved || c.Run == current.Run || source.Run != c.Run || c.Run != ap.Run || c.Node != ap.Node || c.Attempt != ap.Attempt ||
		c.Memory != e.MemoryRef || c.Partition == "" || c.Session == "" || c.Verified || c.At.After(now) || now.Sub(c.At) > time.Duration(e.Memory.TTLMinutes)*time.Minute ||
		source.WorkScope() != current.WorkScope() || source.Status != workflow.RunConverged || current.Status != workflow.RunSuspended || current.SuspendWhy != workflow.SuspendAgentCLI ||
		current.Verify == nil || !current.Verify.OK || current.Verify.AuditID != proof.Revision ||
		c.Stage != schemelib.StageKindDevelopment || a.Stage != c.Stage || b.Stage != schemelib.StageKindVerification ||
		c.Unit == "" || a.Unit.Name != c.Unit || a.Unit.Repo == "" || workcontext.ID(a.Unit) != workcontext.ID(b.Unit) ||
		c.Input == "" || c.Input != a.Digest || c.Input != b.Digest || c.Input != plan.Delivery.Digest ||
		proof.Run != current.Run || proof.Plan != c.Plan || proof.InputDigest != c.Input || len(proof.NotRun) > 0 ||
		!graphDigest.MatchString(c.Artifact) || proof.Revision != c.Artifact || !slices.Contains(b.Unit.AcceptanceRefs, ap.Criterion) {
		return none, false
	}
	w := source.Worker
	if w == nil || w.Run != source.Run || w.Plan != c.Plan || w.Attempt != c.Attempt || w.Node != c.Node || w.Process != "exited" || w.WorkspaceLock != "released" || w.Session != "" && w.Session != c.Session {
		return none, false
	}
	var dev, verify *lifecycle.Stage
	for i := range plan.Stages {
		stage := &plan.Stages[i]
		if stage.Unit != c.Unit {
			continue
		}
		switch stage.Kind {
		case a.Stage:
			if dev != nil {
				return none, false
			}
			dev = stage
		case b.Stage:
			if verify != nil {
				return none, false
			}
			verify = stage
		}
	}
	if dev == nil || verify == nil || dev.Uncertain || verify.Uncertain || dev.Run != source.Run || dev.State != schemelib.StageStateSucceeded ||
		verify.Run != current.Run || verify.State != schemelib.StageStateRunning || dev.System != verify.System {
		return none, false
	}
	passed := map[string]bool{}
	for _, check := range proof.Checks {
		if !check.Passed || passed[check.ID] || !graphDigest.MatchString(check.EvidenceSHA256) {
			return none, false
		}
		passed[check.ID] = true
	}
	if len(passed) == 0 || len(b.Acceptance[ap.Criterion].Evidence) == 0 || b.Verify(proof.Proofs, passed) != nil {
		return none, false
	}
	for _, lesson := range c.Pending {
		if workcontext.Hash(lesson) != ap.Hash || workflow.RedactSecrets(lesson) != lesson {
			continue
		}
		id := workcontext.ID([]any{"graphiti/promotion/v1", c.Plan, c.Run, c.Node, c.Attempt, c.Input, c.Artifact, ap.Hash})
		return repository.SessionWriteback{Mode: "work-memory", Note: sessionpolicy.PromotionPrefix + id, At: c.At.Format(time.RFC3339Nano), Resource: c.Partition, SessionID: c.Session, Subject: c.Agent, Verdict: "done", Lessons: []string{lesson}}, true
	}
	return none, false
}

// graphWorkerMemory projects only the rows of the current work partition.
// Neither an old approval nor a retry is allowed to renew its source.
type graphWorkerMemory struct {
	sessionpolicy.Reader
	sessionpolicy.Ledger
	lib    *workcontext.Library
	run    workflow.RunRecord
	memory string
	hashes map[string]string
}

func (g *graphWorkerMemory) ReviewedLessons(ctx context.Context, wb repository.SessionWriteback) ([]string, bool) {
	if g.lib == nil || g.run.Delivery == nil || len(wb.Lessons) != 1 {
		return nil, false
	}
	rev := g.lib.Review(wb.Note)
	if rev == nil || rev.Lesson != workcontext.Hash(wb.Lessons[0]) {
		return nil, false
	}
	source := g.lib.Attempt(rev.Source, rev.Node, rev.Attempt)
	verifier := g.lib.Attempt(rev.Verifier, rev.VerifierNode, rev.VerifierAttempt)
	a := g.run.Delivery
	if source == nil || verifier == nil || !verifier.Verified || source.Verified ||
		source.Plan != g.run.Involved || verifier.Plan != source.Plan || source.Memory != g.memory || verifier.Memory != g.memory ||
		source.Partition != wb.Resource || source.Session != wb.SessionID || source.Unit != a.Unit.Name || verifier.Unit != source.Unit ||
		source.Input != a.Digest || verifier.Input != source.Input || source.Artifact == "" || source.Artifact != verifier.Artifact ||
		!slices.Contains(source.Pending, wb.Lessons[0]) || !slices.Contains(a.Unit.AcceptanceRefs, rev.Criterion) {
		return nil, false
	}
	kind, scope, name, err := sessionpolicy.Split(source.Plan)
	if err != nil || kind != schemelib.KindChangePlan {
		return nil, false
	}
	obj, err := g.Get(ctx, kind, scope, name)
	if err != nil || obj == nil {
		return nil, false
	}
	plan, err := lifecycle.ReadPlan(obj)
	if err != nil || plan.Delivery == nil || plan.Delivery.Digest != source.Input {
		return nil, false
	}
	for _, record := range []*workcontext.AttemptRecord{source, verifier} {
		found := false
		for _, st := range plan.Stages {
			if st.Unit != record.Unit || st.Kind != record.Stage {
				continue
			}
			if found || st.Uncertain || st.Run != record.Run || st.State != schemelib.StageStateSucceeded {
				return nil, false
			}
			found = true
		}
		if !found {
			return nil, false
		}
	}
	var favored []string
	for _, m := range source.Manifest {
		if m.Hash == "" || g.hashes[m.Ref] != m.Hash {
			return nil, false
		}
		if slices.Contains(rev.References, m.Ref) && slices.Contains(source.Reads, m.Ref) && slices.Contains(source.Citations, m.Ref) {
			favored = append(favored, m.Ref)
		}
	}
	return favored, true
}

// Reuse the pinned worker assembly path. A stale binding, hidden source,
// expired review or changed plan must never produce positive evidence.
func (r *connectorAgentRuntime) replayLessons(ctx context.Context, a *workcontext.AttemptRecord) []apiserver.LessonEvidence {
	if a.Stage != schemelib.StageKindDevelopment || a.Partition == "" || r.ops == nil || r.ops.runs == nil || r.library == nil {
		return nil
	}
	run, ok := r.ops.runs.RunOf(a.Run)
	if !ok || run.Status != workflow.RunConverged || run.Involved != a.Plan || run.Delivery == nil || run.Delivery.Digest != a.Input || run.Worker == nil || run.Worker.Attempt != a.Attempt || run.Worker.Node != a.Node {
		return nil
	}
	for _, n := range run.Nodes {
		if n.Name != a.Node || n.AgentRef != a.Agent || n.AgentWorkRef == "" {
			continue
		}
		e, err := resolveWorker(ctx, r.repo, run.WorkScope(), &n)
		if err != nil || e.MemoryRef != a.Memory || !e.Memory.Uses(sessionpolicy.GraphitiSource) {
			return nil
		}
		for ref, version := range e.Versions {
			if run.Delivery.Bindings.Versions[ref] != version {
				return nil
			}
		}
		partition, pack, err := r.workerContext(ctx, run, n, e, workflowAgentInputs(run, n, r.ops.memo))
		if err != nil || partition != a.Partition {
			return nil
		}
		u, ok := pack["memory"].(sessionpolicy.Usage)
		if !ok {
			return nil
		}
		var out []apiserver.LessonEvidence
		for _, note := range u.Promotions {
			rev := r.library.Review(note)
			if rev != nil && rev.Source == a.Run && rev.Node == a.Node && rev.Attempt == a.Attempt {
				out = append(out, apiserver.LessonEvidence{Verifier: rev.Verifier, Criterion: rev.Criterion, Lesson: rev.Lesson})
			}
		}
		return out
	}
	return nil
}
