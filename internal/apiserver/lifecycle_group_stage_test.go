package apiserver

import (
	"context"
	"testing"

	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// A group definition is shared, but the workflow runner receives a distinct
// reviewed request on behalf of each system, even without a tracking Task.
func TestGroupStageDispatchKeepsSystemAndContext(t *testing.T) {
	sch, err := scheme.Load(setup.DefaultScheme())
	if err != nil {
		t.Fatal(err)
	}
	sch.EnableDocuments()
	sch.EnableLifecycle()
	r, err := repository.OpenSQLite(t.TempDir()+"/docs.db", sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ctx := repository.WithDocumentAccess(t.Context(), "test", func(_, _ string) bool { return true })
	write := func(obj *lc.Object) {
		t.Helper()
		if _, _, err := r.Write(ctx, obj, "test", ""); err != nil {
			t.Fatal(err)
		}
	}
	write(lc.Body("ServiceDesc", "team", "team", lc.Map{"goalRef": "team/docs/goal.md", "descRef": "team/docs/desc.md"}, nil, 0))
	for _, system := range []string{"books", "music"} {
		write(lc.Body("ServiceDesc", system, system, lc.Map{"parent": "team", "schemeRef": "default", "initialState": "design"}, nil, 0))
		write(lc.Body("SystemScheme", system, "default", lc.Map{"workflows": lc.Map{}}, nil, 0))
	}
	profiles := lc.Map{}
	for _, stage := range []string{"development", "deployment", "verification"} {
		profiles[stage] = lc.Map{"stage": stage, "nodes": []string{"start", "worker"}, "transitions": []lc.Map{{"from": "Idle", "on": "advance", "to": "Executing"}},
			"agents": lc.Map{"worker": lc.Map{"agentRef": "Agent/global/runner", "agentWorkRef": "WorkScheme/global/" + stage}}}
	}
	write(lc.Body("Workflow", "team", "shared", lc.Map{"enabled": true, "planStages": profiles,
		"phases": []lc.Map{{"name": "start", "phase": "Idle", "unit": "gate"}, {"name": "worker", "phase": "Executing", "unit": "agent"}}}, nil, 0))
	runner := &fakeManualRun{out: workflow.StartOutcome{Accepted: true, RunID: 21}}
	l := systemLifecycle{deps: &deps{sch: sch, objects: r, o: &options{manualRun: runner, deliveryWorkflow: func(_ context.Context, obj *lc.Object, system string) workflow.SpecView {
		docs := workflow.DocsSpecs{Lookup: func(string) ([]byte, bool) { return obj.Content, true }}
		v := docs.ResolveSpec(obj.Name)
		if len(v.Nodes) != 2 || v.Nodes[1].AgentRef != "Agent/global/runner" {
			t.Fatalf("missing shared agent: %s", v.BindingError)
		}
		return v
	}}}}
	g, err := l.graph(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, system := range []string{"books", "music"} {
		p, err := g.Plan(ctx, lc.Request{Operation: "state", System: system, State: "syncing"}, nil)
		if err != nil || len(p.Blockers) != 0 || len(p.Objects()) != 0 || p.TaskRef != "" || len(p.Stages) != 4 {
			t.Fatal(err, p.Blockers)
		}
		frozen, err := lc.ReadPlan(p.Record(system, 0))
		if err != nil {
			t.Fatal(err)
		}
		if err := l.startStage(ctx, &frozen, 1, g, "reviewer"); err != nil {
			t.Fatal(err)
		}
		rec := runner.rec
		if rec.ChangeSystem != system || rec.ChangeStage != "development" || rec.ReplayWorkflowScope != "team" || rec.PlanInputs == nil || rec.PlanInputs.StageScheme != "SystemScheme/"+system+"/default" || rec.Involved != frozen.Receipt || runner.bind.Target != "shared" {
			t.Fatal("dispatch lost system or approved input")
		}
		if _, err := lc.ReviewedStage(ctx, r, "team", "shared", system, rec.ChangeStage, rec.PlanInputs.StageScheme, rec.PlanInputs.Versions); err != nil {
			t.Fatal(err)
		}
	}
}
