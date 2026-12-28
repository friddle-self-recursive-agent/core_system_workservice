package apiserver

import (
	"context"
	"maps"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestQueuedDocumentStaysSeparate(t *testing.T) {
	sch, err := scheme.Load(setup.DefaultScheme())
	if err != nil {
		t.Fatal(err)
	}
	sch.EnableDocuments()
	sessionpolicy.Register(sch)
	sch.EnableLifecycle()
	repo, err := repository.OpenSQLite(t.TempDir()+"/docs.db", sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	ctx := repository.WithDocumentAccess(t.Context(), "test", func(_, _ string) bool { return true })
	const doc = "Doc/app/request"
	const other = "Provider/global/service"
	for _, o := range []*lc.Object{
		lc.Body("ServiceDesc", "app", "app", lc.Map{"initialState": "design", "schemeRef": "default"}, nil, 0),
		lc.Body("Workflow", "global", "task", lc.Map{"enabled": true}, nil, 0),
		lc.Body("Doc", "app", "request", lc.Map{"topic": "summary"}, nil, 0),
		lc.Body("RuleScheme", "global", lc.SyncFlowPolicyName, lc.Map{"syncFlow": lc.Map{"maxSyncing": 1}}, nil, 0),
		lc.Body("SystemScheme", "app", "default", lc.Map{"approval": lc.Map{"mode": "human"}, "workflows": lc.Map{"development": "Workflow/global/task", "verification": "Workflow/global/task"}}, nil, 0),
		lc.Body("ChangeScheme", "app", "review", lc.Map{"triggers": []string{"SystemChannel"}, "stages": []string{"development", "verification"}}, nil, 0),
	} {
		if _, _, err := repo.Write(ctx, o, "test", ""); err != nil {
			t.Fatal(err)
		}
	}
	runner := &fakeManualRun{}
	runs := &w7refRuns{}
	perm := permission.NewLoadedSystem()
	l := &systemLifecycle{deps: &deps{sch: sch, objects: repo, applier: &apply.Engine{Sch: sch, Repo: repo}, runs: runs, publisher: &eventpub.Publisher{Sch: sch, Bus: eventbus.NewBus(nil)}, o: &options{manualRun: runner, perm: perm, deliveryWorkflow: func(context.Context, *lc.Object, string) workflow.SpecView { return workflow.SpecView{} }}}}
	graph := func() *lc.Graph {
		t.Helper()
		g, err := l.graph(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	g := graph()
	sys, _ := g.System("app")
	queued, err := l.enqueueWaiting(ctx, repo, g, sys, other, "update", "1", "update", "", map[string]string{doc: "r2", other: "r1"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/v1/system/lifecycle", nil)
	req.Header.Set(SubjectHeader, `{"user":"operator","roles":["global/admin"]}`)
	req = withSubjectSource(req, SubjectSourceSession)
	q := lc.Request{Operation: "state", System: "app", State: "syncing", QueuedDocument: doc}
	preview, err := l.run(req, q)
	if err != nil || preview.Phase != "Planned" {
		t.Fatal(preview, err)
	}
	q.Confirm = preview.Digest
	p, err := l.run(req, q)
	if err != nil || p.Ref != queued || p.Phase != "NeedsReview" {
		t.Fatal(p, err)
	}
	current := func() lc.PlanEntry {
		t.Helper()
		g := graph()
		sys, _ := g.System("app")
		for _, e := range g.Plans {
			if e.Receipt == sys.Receipt {
				return e
			}
		}
		t.Fatal("missing current plan")
		return lc.PlanEntry{}
	}
	for i := 0; i < 2; i++ {
		if err = l.reconcile(ctx); err != nil || runner.calls != i {
			t.Fatal("unexpected auto-start", runner.calls, err)
		}
		id := int64(i + 1)
		runner.out = workflow.StartOutcome{Accepted: true, RunID: id}
		_, err = l.progress(ctx, subjectFrom(req, nil), stepRequest{Ref: p.Receipt, Revision: current().Revision, Step: i})
		if err != nil || runner.calls != i+1 {
			t.Fatal(err, current())
		}
		rec := runner.rec
		if rec.PlanInputs == nil || rec.PlanInputs.QueuedDocument != doc || len(rec.PlanInputs.Documents) != 1 || rec.PlanInputs.Documents[doc] == "" || strings.Contains(rec.Note, other) {
			t.Fatal(rec.PlanInputs, rec.Note)
		}
		runs.st.Runs = append(runs.st.Runs, workflow.RunRecord{Run: id, Workflow: "task", WorkflowScope: "global", Status: workflow.RunConverged, Involved: rec.Involved, DedupKey: rec.DedupKey, Verify: &workflow.VerifyVerdict{OK: true, PassChecks: 1, Findings: []workflow.VerifyFinding{{Rule: "request", Severity: "pass"}}}})
		if err = l.reconcile(ctx); err != nil {
			t.Fatal(err)
		}
	}
	latest := current()
	if latest.Loop.State != "waiting" || latest.Target != other || !maps.Equal(latest.Loop.Pending, map[string]string{other: "r1"}) {
		t.Fatal(latest, latest.Loop)
	}
}
