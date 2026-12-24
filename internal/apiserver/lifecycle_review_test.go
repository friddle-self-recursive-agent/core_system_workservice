package apiserver

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestReviewRemainingStages(t *testing.T) {
	for _, variant := range []string{"approve", "failure", "paused", "pending", "workflow-changed", "recovery", "other-system", "partial", "replacement"} {
		t.Run(variant, func(t *testing.T) {
			sch, err := scheme.Load(setup.DefaultScheme())
			if err != nil {
				t.Fatal(err)
			}
			sch.EnableDocuments()
			sch.EnableLifecycle()
			repo, err := repository.OpenSQLite(t.TempDir()+"/docs.db", sch, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			defer repo.Close()
			ctx := repository.WithDocumentAccess(t.Context(), "test", func(_, a string) bool { return true })
			write := func(obj *lc.Object) int64 {
				t.Helper()
				rv, _, err := repo.Write(ctx, obj, "test", "")
				if err != nil {
					t.Fatal(err)
				}
				return rv
			}
			write(lc.Body("ServiceDesc", "app", "app", lc.Map{"initialState": "design"}, nil, 0))
			plan := lc.Plan{Digest: lc.Hash("review"), Phase: "NeedsReview", Operation: "state", Target: "app", Systems: []string{"app"},
				Loop:   &lc.SystemLoop{State: "syncing", System: "app", Sequence: 1, Mode: "human", Level: 1},
				Stages: []lc.Stage{{System: "app", Kind: "document", State: "SyncRequired"}}}
			for _, k := range []string{"development", "deployment", "verification"} {
				rv := write(lc.Body("Workflow", "global", k, lc.Map{"enabled": true}, nil, 0))
				plan.Stages = append(plan.Stages, lc.Stage{System: "app", Kind: k, State: "AwaitingApproval", Workflow: "Workflow/global/" + k, WorkflowRevision: rv})
			}
			start := 0
			switch variant {
			case "partial":
				plan.Stages[0].State = "Succeeded"
				plan.Stages[0].ApprovedBy = "first"
				start = 1
			case "workflow-changed":
				plan.Stages[3].WorkflowRevision++
			case "pending":
				plan.Loop.Pending = map[string]string{"Doc/app/input": "2"}
			case "recovery":
				plan.Stages[2].State = lc.AwaitingRecovery
			case "other-system":
				plan.Stages[2].System = "another"
			}
			obj := plan.Record("app", 0)
			q := stepRequest{Ref: lc.ID(obj), Revision: write(obj), Step: start, ApproveAll: true}
			if variant == "paused" {
				write((lc.Plan{Digest: lc.Hash("pause"), Phase: "Completed", Operation: "state", Systems: []string{"app"}, Loop: &lc.SystemLoop{System: "app", State: "disable", Sequence: 2}}).Record("app", 0))
			}
			runner := &fakeManualRun{out: workflow.StartOutcome{Accepted: true, RunID: 81}}
			runs := &w7refRuns{}
			d := &deps{sch: sch, objects: repo, runs: runs, applier: &apply.Engine{Sch: sch, Repo: repo}, o: &options{perm: permission.NewLoadedSystem(), manualRun: runner}}
			post := func(input stepRequest, auth bool, want int) {
				t.Helper()
				body, _ := json.Marshal(input)
				req := httptest.NewRequest("POST", "/v1/system/lifecycle/advance", bytes.NewReader(body))
				req.Header.Set(SubjectHeader, `{"user":"reviewer","roles":["global/admin"]}`)
				if auth {
					req = withSubjectSource(req, SubjectSourceSession)
				}
				res := httptest.NewRecorder()
				(&systemLifecycle{deps: d}).advance(res, req)
				if res.Code != want {
					t.Fatalf("status=%d want=%d %s", res.Code, want, res.Body.String())
				}
			}
			load := func() (lc.Plan, int64) {
				t.Helper()
				o, e := repo.Get(ctx, obj.Kind, obj.Scope, obj.Name)
				if e != nil {
					t.Fatal(e)
				}
				p, e := lc.ReadPlan(o)
				if e != nil {
					t.Fatal(e)
				}
				return p, o.ResourceVersion
			}
			tick := func() lc.Plan {
				t.Helper()
				if e := (&systemLifecycle{deps: d}).reconcile(ctx); e != nil {
					t.Fatal(e)
				}
				p, _ := load()
				return p
			}
			post(q, false, 403)
			invalid := q
			invalid.Step++
			post(invalid, true, 409)
			invalid = q
			invalid.Retry = true
			post(invalid, true, 409)
			switch variant {
			case "paused", "pending", "workflow-changed", "recovery", "other-system":
				post(q, true, 409)
				p, rv := load()
				if rv != q.Revision || p.Stages[0].PreapprovedBy != "" || runner.calls != 0 {
					t.Fatal("partial approval")
				}
				return
			}
			post(q, true, 200)
			post(q, true, 409)
			p, rv := load()
			if rv != q.Revision+1 || runner.calls != 0 || p.Loop.Mode != "human" {
				t.Fatal("must only record approvals", p)
			}
			for _, s := range p.Stages[start:] {
				if s.PreapprovedBy != "reviewer" || s.Run != 0 || s.State == "Succeeded" {
					t.Fatal(s)
				}
			}
			q.Revision = rv
			post(q, true, 409)
			if variant == "replacement" {
				p.Loop.Pending = map[string]string{"Doc/app/input": "2"}
				write(p.Record("app", rv))
				if p = tick(); p.Phase != "Superseded" || runner.calls != 0 {
					t.Fatal(p)
				}
				statuses, e := lc.Statuses(ctx, repo)
				if e != nil || statuses["app"].Preapproved || statuses["app"].Receipt == q.Ref {
					t.Fatal(statuses, e)
				}
				return
			}
			if start == 0 {
				p = tick()
				if p.Stages[0].State != "Succeeded" || runner.calls != 0 {
					t.Fatal("document must finish first", p)
				}
			} else if p.Stages[0].ApprovedBy != "first" {
				t.Fatal("prior reviewer changed")
			}
			p = tick()
			if runner.calls != 1 || runner.rec.Actor != "reviewer" || runner.rec.ChangeStage != "development" || p.Stages[1].ApprovedBy != "reviewer" || p.Stages[1].PreapprovedBy != "" {
				t.Fatal(p, runner)
			}
			runs.st.Runs = []workflow.RunRecord{{Run: 81, Status: workflow.RunSuspended}}
			tick()
			if runner.calls != 1 {
				t.Fatal("duplicate run")
			}
			if variant == "failure" {
				runs.st.Runs[0].Status = workflow.RunFailed
				p = tick()
				tick()
				if p.Phase != "Failed" || p.Stages[2].PreapprovedBy != "" || runner.calls != 1 {
					t.Fatal("approval survived failure", p)
				}
				return
			}
			runs.st.Runs[0].Status = workflow.RunConverged
			tick()
			if runner.calls != 1 {
				t.Fatal("poll launched next stage")
			}
			runner.out.RunID = 82
			p = tick()
			if runner.calls != 2 || runner.rec.ChangeStage != "deployment" || p.Stages[2].ApprovedBy != "reviewer" {
				t.Fatal(p)
			}
			runs.st.Runs[0].Run = 82
			tick()
			runner.out.RunID = 83
			tick()
			if runner.calls != 3 || runner.rec.ChangeStage != "verification" {
				t.Fatal(runner)
			}
			runs.st.Runs[0].Run = 83
			p = tick()
			if p.Phase != "Failed" || p.Loop.State == "insync" {
				t.Fatal("approval replaced verification evidence", p)
			}
		})
	}
}
