package main

import (
	"context"
	"encoding/json"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func TestGraphitiPromoteAcrossAttempts(t *testing.T) {
	e, err := sessionpolicy.Imports(t.Context(), nil, "team", []string{sessionpolicy.GraphitiMemory})
	if err != nil {
		t.Fatal(err)
	}
	const planRef = "ChangePlan/team/change-cccccccccccccccccccccccc"
	const lesson = "check the ordered ledger"
	const attempt = "2026-01-02T03:04:05Z"
	artifact := strings.Repeat("a", 64)
	digest := strings.Repeat("c", 64)
	const unit = "checkout"
	assignment := delivery.Assignment{Unit: delivery.Unit{Name: unit, Repo: "repository", WritePaths: []string{"pkg"}, AcceptanceRefs: []string{"AC1"}}, Stage: "development", Digest: digest, Acceptance: map[string]delivery.Criterion{
		"AC1": {Owner: unit, Level: "unit", Evidence: []string{"ledger"}}}}
	source := workflow.RunRecord{Run: 1, Phase: "Build", Status: workflow.RunConverged, WorkflowScope: "team", Involved: planRef, Delivery: &assignment, History: []workflow.HistoryRow{{To: "Build", On: workflow.EdgeAgentCLISpawn, At: attempt}},
		Worker: &workflow.WorkerReport{Run: 1, Plan: planRef, Attempt: attempt, Node: "compile", Process: "exited", WorkspaceLock: "released", Session: "dev"}}
	verify := assignment
	verify.Stage = "verification"
	current := workflow.RunRecord{Run: 2, Status: workflow.RunSuspended, SuspendWhy: workflow.SuspendAgentCLI, Verify: &workflow.VerifyVerdict{OK: true, AuditID: artifact}, WorkflowScope: "team", Involved: planRef, Delivery: &verify}
	plan := lifecycle.Plan{Digest: digest, Delivery: &delivery.Snapshot{Digest: digest}, Stages: []lifecycle.Stage{
		{System: "team", Kind: "development", Unit: unit, Run: 1, State: schemelib.StageStateSucceeded},
		{System: "team", Kind: "verification", Unit: unit, Run: 2, State: schemelib.StageStateRunning},
	}}
	proof := workflow.ConnectorVerification{Run: 2, Plan: planRef, Revision: artifact, InputDigest: digest,
		Checks: []workflow.ConnectorCheck{{ID: "ledger", Passed: true, EvidenceSHA256: strings.Repeat("e", 64)}},
		Proofs: []delivery.Proof{{Criterion: "AC1", Owner: unit, Level: "unit", Checks: []string{"ledger"}}}}
	ap := lessonApproval{Run: 1, Attempt: attempt, Node: "compile", Criterion: "AC1", Hash: workcontext.Hash(lesson)}
	key := e.Partition("team", "builder", "repo")
	res := connectorAgentReceipt{ArtifactSHA256: artifact, Status: "completed", Decision: "advance", SessionID: "dev", WriteSet: &delivery.WriteSet{Repo: "repository", InputDigest: digest, Paths: []string{"pkg/file.go"}}}
	pack := &workcontext.Pack{Manifest: []workcontext.Entry{{Ref: "Doc/team/order", Hash: "a"}}, Sources: map[string]workcontext.Source{"Doc/team/order": {RawHash: "a"}}}
	data, _ := json.Marshal(map[string]any{"verdict": "done", "lessons": []string{lesson, "unapproved"}, "contextFeedback": map[string]any{"citations": []string{"Doc/team/order", "Doc/team/outside"}}})
	c := graphReceipt(source, workflow.NodeView{Name: "compile"}, e, key, pack, []string{"Doc/team/order"}, res, string(data), false)
	if c == nil || len(c.Pending) != 2 || len(c.Citations) != 1 || len(c.Reads) != 1 || c.Verified {
		t.Fatalf("%+v", c)
	}
	lib, _ := workcontext.New(nil, nil)
	if err := lib.SaveAttempt(*c); err != nil {
		t.Fatal(err)
	}
	stored := lib.Attempt(1, "compile", attempt)
	if stored == nil || lib.Attempt(1, "compile", "retry") != nil {
		t.Fatal("attempt mix")
	}
	now := time.Now()
	wb, ok := promoteGraphiti(plan, source, current, *stored, e, ap, &proof, now)
	if !ok || len(wb.Lessons) != 1 || wb.Lessons[0] != lesson || wb.Resource != key || wb.SessionID != "dev" {
		t.Fatalf("%+v", wb)
	}
	t.Run("persisted connector handoff", func(t *testing.T) {
		db, err := runtimestore.Open("sqlite", filepath.Join(t.TempDir(), "run.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		encode := func(v any) string {
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
		active := current
		active.Phase = "Verify"
		active.History = []workflow.HistoryRow{{To: "Verify", On: workflow.EdgeAgentCLISpawn, At: "2026-01-02T03:14:05Z"}}
		for _, run := range []workflow.RunRecord{source, active} {
			spec := schemelib.RunRecordSpec{EngineStatus: run.Status, WorkflowScope: run.WorkflowScope, Worker: encode(run.Worker), Delivery: encode(run.Delivery), SuspendWhy: run.SuspendWhy}
			err = db.AppendRun(runtimestore.RunRow{Run: run.Run, Workflow: "worker", Status: run.Status, Involved: run.Involved, Phase: run.Phase, SpecJSON: encode(spec), HistoryJSON: encode(run.History), VerifyJSON: encode(run.Verify)})
			if err != nil {
				t.Fatal(err)
			}
		}
		dbRuns := workflow.NewRunLog(&workflow.RunOptions{Store: db})
		repo := &graphReceiptStore{plan: plan.Record("team", 1)}
		journal, _ := workcontext.New(nil, nil)
		runtime := &connectorAgentRuntime{repo: repo, library: journal, ops: &opsRunBridge{runs: dbRuns}}
		runtime.graphitiAttempt(t.Context(), source, workflow.NodeView{Name: "compile"}, e, key, pack, []string{"Doc/team/order"}, res, string(data), false)
		if len(repo.rows) != 0 {
			t.Fatal("premature promotion")
		}
		approval := ap
		approval.SupportedRefs = []string{"Doc/team/order"}
		receipt := connectorAgentReceipt{Status: "completed", Decision: "advance", SessionID: "verifier", Verification: &proof, LessonApprovals: []lessonApproval{approval}}
		runtime.graphitiAttempt(t.Context(), active, workflow.NodeView{Name: "check"}, e, "verification", pack, nil, receipt, "", true)
		if len(repo.rows) != 1 || repo.rows[0].Resource != key || repo.rows[0].Lessons[0] != lesson {
			t.Fatalf("unexpected ledger: %+v", repo.rows)
		}
		if review := journal.Review(repo.rows[0].Note); review == nil || len(review.References) != 1 || review.Verifier != 2 {
			t.Fatal(review)
		}
	})
	t.Run("reviewed read and invalidation", func(t *testing.T) {
		projected := plan
		projected.Stages = append([]lifecycle.Stage{}, plan.Stages...)
		projected.Stages[1].State = schemelib.StageStateSucceeded
		confirmation := workcontext.AttemptRecord{Run: 2, Plan: planRef, Stage: "verification", Unit: unit, Input: digest, Artifact: artifact, Memory: e.MemoryRef, Node: "check", Attempt: "second", At: now, Verified: true}
		if err := lib.SaveAttempt(confirmation); err != nil {
			t.Fatal(err)
		}
		evidence := workcontext.LessonReview{Source: 1, Node: "compile", Attempt: attempt, Verifier: 2, VerifierNode: "check", VerifierAttempt: "second", Lesson: ap.Hash, Criterion: "AC1", Proof: workcontext.ID(proof), References: []string{"Doc/team/order"}}
		if err := lib.SaveReview(wb.Note, evidence); err != nil {
			t.Fatal(err)
		}
		obj := &graphPlanReader{obj: projected.Record("team", 2)}
		reader := &graphWorkerMemory{Reader: obj, Ledger: &workerMemoryStore{rows: []repository.SessionWriteback{wb}}, lib: lib, run: source, memory: e.MemoryRef, hashes: map[string]string{"Doc/team/order": "a"}}
		if refs, ok := reader.ReviewedLessons(t.Context(), wb); !ok || len(refs) != 1 {
			t.Fatal("approved source missing", refs)
		}
		recall := func(want bool) {
			t.Helper()
			prompt, usage := e.RecallPinnedWorker(t.Context(), reader, nil, key, "check", nil, nil, nil, now, reader.hashes)
			if (len(usage.Promotions) == 1 && usage.Promotions[0] == wb.Note) != want {
				t.Fatalf("unexpected replay %v", usage.Promotions)
			}
			if strings.Contains(prompt, lesson) != want {
				t.Fatalf("want lesson %v got %s", want, prompt)
			}
		}
		recall(true)
		reader.hashes["Doc/team/order"] = "b"
		recall(false)
		reader.hashes["Doc/team/order"] = "a"
		projected.Stages[1].Run = 3
		obj.obj = projected.Record("team", 3)
		recall(false)
	})
	for _, tc := range []string{"revision", "scope", "retry", "node", "input", "verdict", "coverage", "unit", "unapproved", "expired", "superseded", "unbound", "rejected", "memory", "task", "unrecorded", "notPending"} {
		t.Run(tc, func(t *testing.T) {
			v, src, dev, auth, p, pr, clock := current, source, *stored, ap, plan, proof, now
			worker := *source.Worker
			src.Worker = &worker
			p.Stages = append([]lifecycle.Stage{}, plan.Stages...)
			switch tc {
			case "revision":
				pr.Revision = strings.Repeat("e", 64)
			case "scope":
				v.WorkflowScope = "other"
			case "retry":
				worker.Attempt = "newer"
			case "node":
				auth.Node = "other"
			case "input":
				pr.InputDigest = "changed"
			case "verdict":
				pr.NotRun = []string{"ledger"}
			case "coverage":
				pr.Proofs = nil
			case "unit":
				dev.Unit = "foreign"
			case "unapproved":
				auth.Hash = workcontext.Hash("other")
			case "expired":
				clock = clock.Add(32 * 24 * time.Hour)
			case "superseded":
				p.Stages[0].Run = 3
			case "unbound":
				src.Worker = nil
			case "rejected":
				p.Stages[1].State = schemelib.StageStateFailed
			case "memory":
				dev.Memory = "another"
			case "unrecorded":
				v.Verify = nil
			case "notPending":
				v.Status = workflow.RunRunning
			case "task":
				src.Involved = "ChangePlan/team/other"
			}
			if _, ok := promoteGraphiti(p, src, v, dev, e, auth, &pr, clock); ok {
				t.Fatal("invalid promotion")
			}
		})
	}
}

type graphPlanReader struct{ obj *repository.Object }

func (g *graphPlanReader) Get(_ context.Context, k, scope, name string) (*repository.Object, error) {
	if g.obj.Kind != k || g.obj.Scope != scope || g.obj.Name != name {
		return nil, repository.ErrNotFound
	}
	return g.obj, nil
}

type graphReceiptStore struct {
	workerMemoryStore
	plan *repository.Object
}

func (g *graphReceiptStore) Get(ctx context.Context, k, s, n string) (*repository.Object, error) {
	return (&graphPlanReader{g.plan}).Get(ctx, k, s, n)
}
