package apiserver

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func TestSystemFacetsAggregateChildState(t *testing.T) {
	sch, err := scheme.Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: ServiceDesc, storage: 'systems/<name>/system.yaml'}
    - {kind: ChangePlan, storage: 'systems/<name>/plans/<name>.yaml'}
`))
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("a", 64)
	plan := "apiVersion: core/v1\nkind: ChangePlan\nmetadata: {name: change-" + digest[:24] + ", scope: child}\nspec:\n  digest: " + digest + "\n  operation: state\n  target: child\nstatus:\n  phase: Completed\n  systemLoop: {system: child, state: outofsync, sequence: 1, mode: auto, authLevel: 1}\n"
	objects := &fakeObjSrc{objs: []*repository.Object{
		{Kind: schemelib.KindServiceDesc, Scope: "parent", Name: "parent", Content: []byte("spec: {}\n")},
		{Kind: schemelib.KindServiceDesc, Scope: "child", Name: "child", Content: []byte("spec: {parent: parent}\n")},
		{Kind: schemelib.KindChangePlan, Scope: "child", Name: "change-" + digest[:24], Content: []byte(plan)},
	}}
	facets := readSystemFacets(context.Background(), objects, sch)
	if got := facets.Systems["parent"].AggregateState; got != "outofsync" {
		t.Fatalf("parent aggregate state = %q, want outofsync", got)
	}
	if got := facets.Systems["child"].AggregateState; got != "outofsync" {
		t.Fatalf("child aggregate state = %q", got)
	}
}
