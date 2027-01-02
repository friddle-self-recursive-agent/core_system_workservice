package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestDocumentDelivery(t *testing.T) {
	root := t.TempDir()
	path := "global/workflows/sample.yaml"
	src := tree{path: []byte("apiVersion: core/v1\r\nkind: Workflow\r\nmetadata: {scope: global, name: sample}\r\nspec: {enabled: false}\r\n")}
	f := filepath.Join(root, "source", path)
	if err := os.MkdirAll(filepath.Dir(f), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, src[path], 0600); err != nil {
		t.Fatal(err)
	}
	c := config{System: "demo", Repo: "demo/docs", Role: "development", Unit: "docs", Root: root, Scheme: "../../internal/setup/default_scheme.yaml", SourceSHA256: src.hash()}
	var q request
	p := &q.Payload
	p.Delivery = delivery.Assignment{Digest: workcontext.Hash("inputs"), Unit: delivery.Unit{Name: c.Unit, Repo: c.Repo, WritePaths: []string{"global/"}, AcceptanceRefs: []string{check}},
		Acceptance: map[string]delivery.Criterion{check: {Owner: c.Unit, Level: "unit", Evidence: []string{check}}}}
	p.Execution = workflow.WorkerReport{Plan: "ChangePlan/demo/sample", Node: "build", Attempt: "first", Run: 1}
	q.Op, p.Delivery.Stage = "docs-development", "development"
	build, err := c.execute(t.Context(), q)
	if err != nil || build["artifactSHA256"] == src.hash() || build["lessonApprovals"] != nil {
		t.Fatal(build, err)
	}
	if _, err = c.execute(t.Context(), q); err == nil {
		t.Fatal("overwrote candidate")
	}
	p.Execution.Run, p.Execution.Node = 2, "publish"
	q.Op, p.Delivery.Stage = "docs-deployment", "deployment"
	if _, err = c.execute(t.Context(), q); err == nil {
		t.Fatal("role override")
	}
	c.Role = "deployment"
	if _, err = c.execute(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	p.Execution.Run, p.Execution.Node = 3, "verify"
	c.Role, q.Op, p.Delivery.Stage = "verification", "docs-verification", "verification"
	got, err := c.execute(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	v := got["verification"].(workflow.ConnectorVerification)
	approval := got["lessonApprovals"].([]map[string]any)[0]
	if len(v.Checks) != 1 || !v.Checks[0].Passed || v.Revision != build["artifactSHA256"] || approval["sourceRun"] != int64(1) || approval["lessonSHA256"] != workcontext.Hash(lesson) || len(got["writeSet"].(*delivery.WriteSet).Paths) != 0 {
		t.Fatal(got)
	}
	live := filepath.Join(root, workcontext.ID([]string{p.Execution.Plan, p.Delivery.Digest, c.Unit}), "release", "docs", path)
	if err := os.WriteFile(live, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if result, err := c.execute(t.Context(), q); err == nil || result != nil {
		t.Fatal("approved changed release")
	}
}
