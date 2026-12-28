package main

import (
	"context"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type queuedDocFixture struct{ workerMemoryStore }

func (*queuedDocFixture) Get(_ context.Context, k, s, n string) (*repository.Object, error) {
	if k != "Doc" || s != "app" || n != "brief" {
		return nil, repository.ErrNotFound
	}
	return &repository.Object{Kind: k, Scope: s, Name: n, ResourceVersion: 1, Content: []byte("reviewed brief")}, nil
}

func TestQueuedDocumentWorkerAccess(t *testing.T) {
	ctx := repository.WithDocumentAccess(t.Context(), "agent", func(s, a string) bool { return s == "app" && a == "read" })
	r := &connectorAgentRuntime{repo: &queuedDocFixture{}}
	e, err := sessionpolicy.Resolve(ctx, nil, "app", "WorkScheme/global/default", nil)
	if err != nil {
		t.Fatal(err)
	}
	n := workflow.NodeView{AgentRef: "Agent/global/worker", AgentWorkRef: e.Ref}
	const ref = "Doc/app/brief"
	b := &delivery.Bindings{StageScheme: "SystemScheme/app/default", QueuedDocument: ref, Documents: map[string]string{ref: workcontext.Hash("reviewed brief")}}
	run := workflow.RunRecord{Involved: "ChangePlan/app/review", PlanInputs: b, RunRequest: &workflow.RunRequest{System: "app", Stage: "development"}}
	in := map[string]any{}
	if _, _, err = r.workerContext(ctx, run, n, e, in); err != nil {
		t.Fatal(err)
	}
	pack := in["work"].(map[string]any)["contextPack"].(*workcontext.Pack)
	if pack.Sources[ref].Body != "reviewed brief" {
		t.Fatal(pack)
	}
	if _, _, err = r.workerContext(t.Context(), run, n, e, in); err == nil {
		t.Fatal("no document access")
	}
	b.Documents[ref] = "stale"
	if _, _, err = r.workerContext(ctx, run, n, e, in); err == nil {
		t.Fatal("unexpected content accepted")
	}
	b.QueuedDocument = "Doc/other/brief"
	if _, _, err = r.workerContext(ctx, run, n, e, in); err == nil {
		t.Fatal("foreign document accepted")
	}
}
