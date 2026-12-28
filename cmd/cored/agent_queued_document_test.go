package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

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

func TestQueuedDocumentOperatorAttachment(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CORE_SYSTEM_WORK_ATTACHMENTS", dir)
	const ref = "Doc/app/brief"
	const text = "content provided outside the store"
	b := &delivery.Bindings{StageScheme: "SystemScheme/app/default", QueuedDocument: ref, Documents: map[string]string{ref: workcontext.Hash(text)}}
	run := workflow.RunRecord{Run: 17, Workflow: "ship", WorkflowScope: "global", Involved: "ChangePlan/app/one", PlanInputs: b, RunRequest: &workflow.RunRequest{System: "app", Stage: "development", WorkflowRef: "Workflow/global/ship"}}
	ctx := t.Context()
	e, err := sessionpolicy.Resolve(ctx, nil, "app", "WorkScheme/global/default", nil)
	if err != nil {
		t.Fatal(err)
	}
	n := workflow.NodeView{AgentRef: "Agent/global/worker", AgentWorkRef: e.Ref}
	a := planAttachment{Plan: run.Involved, Document: ref, Workflow: run.RunRequest.WorkflowRef, Recipients: map[string]string{"development": n.AgentRef}, ExpiresAt: time.Now().Add(time.Minute), Text: text}
	file := filepath.Join(dir, workcontext.Hash(run.Involved)+".json")
	install := func(a planAttachment) {
		t.Helper()
		raw, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(file, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	install(a)
	// No read ACL. No document store is available to this worker.
	r := &connectorAgentRuntime{repo: &workerMemoryStore{}}
	check := func(want bool) {
		t.Helper()
		in := map[string]any{}
		_, _, err := r.workerContext(ctx, run, n, e, in)
		if (err == nil) != want {
			t.Fatal("unexpected attachment result", err)
		}
		if want && in["work"].(map[string]any)["contextPack"].(*workcontext.Pack).Sources[ref].Body != text {
			t.Fatal("missing attachment")
		}
	}
	check(true)
	run.ReplayOf = 1
	check(false)
	run.ReplayOf = 0
	run.RunRequest.Stage = "deploy"
	check(false)
	run.RunRequest.Stage = "development"
	n.AgentRef = "Agent/global/other"
	check(false)
	n.AgentRef = "Agent/global/worker"
	n.RefDocs = []string{ref}
	check(false)
	n.RefDocs = nil
	for _, change := range []func(*planAttachment){
		func(p *planAttachment) { p.Plan = "ChangePlan/app/other" },
		func(p *planAttachment) { p.ExpiresAt = time.Now().Add(-time.Minute) },
		func(p *planAttachment) { p.Text = "different" },
		func(p *planAttachment) { p.Workflow = "Workflow/global/other" },
		func(p *planAttachment) { p.Document = "Doc/other/brief" },
	} {
		bad := a
		change(&bad)
		install(bad)
		check(false)
	}
}
