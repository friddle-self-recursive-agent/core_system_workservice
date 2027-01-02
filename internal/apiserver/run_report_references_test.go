package apiserver

import (
	"context"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestRunReportOwnership(t *testing.T) {
	src := &ctxFakeSrc{}
	add := func(kind, scope, name, spec string) {
		src.objs = append(src.objs, &repository.Object{Kind: kind, Scope: scope, Name: name, Content: []byte("spec: {" + spec + "}")})
	}
	add("VerifyReport", "global", "custom", "run: '18'")
	add("AcceptanceDoc", "team", "manual", "run: 18, workflow: inspect, plan: ChangePlan/team/p")
	add("VerifyReport", "team", "verify-run18", "run: 20")
	add("VerifyReport", "other", "other", "run: 18")
	add("AcceptanceDoc", "team", "wrong-run18", "run: 18, workflow: other")
	add("AcceptanceDoc", "global", "approval-run18", "run: 18, plan: ChangePlan/team/other")
	add("VerifyReport", "global", "legacy-run18", "target: demo")
	add("VerifyReport", "global", "legacy-run180", "target: demo")
	add("ImplDoc", "global", "not-a-report", "run: 18")
	rec := workflow.RunRecord{Run: 18, Workflow: "inspect", WorkflowScope: "team", Involved: "ChangePlan/team/p"}
	arts, _ := collectRunDocsAndRawSessions(context.Background(), rec, src)
	want := map[string]bool{"global/custom": true, "team/manual": true, "global/legacy-run18": true}
	for _, a := range arts {
		key := a.Scope + "/" + a.Name
		if !want[key] {
			t.Fatalf("unexpected artifact %s", key)
		}
		delete(want, key)
	}
	if len(want) != 0 {
		t.Fatalf("missing reports %v", want)
	}
}
