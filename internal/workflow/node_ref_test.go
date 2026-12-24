package workflow

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestNodeRefAdmission(t *testing.T) {
	const source = `spec:
  designRef: example/library.md
  phases: [{name: check, phase: Checking, unit: connectops, connector: test, op: verify}]
  transitions: [{from: Checking, on: advance, to: Done}, {from: Checking, on: blocked, to: Halt}]`
	const target = `spec:
  phases: [{name: audit, phase: Auditing, nodeRef: Workflow/global/library#check, nodeRevision: 3}, Done, Halt]
  transitions: [{from: Auditing, on: advance, to: Done}, {from: Auditing, on: blocked, to: Halt}]`
	lookup := func(s, n string, rev int64) ([]byte, error) {
		if rev != 3 || s != "global" || n != "library" {
			return nil, errors.New("missing revision")
		}
		return []byte(source), nil
	}
	raw, err := ExpandNodeRefs([]byte(target), "team", "consumer", lookup)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte("originDesignRef: example/library.md")) || !bytes.Contains(raw, []byte("op: verify")) {
		t.Fatal(string(raw))
	}
	if err := ValidateDecl(raw, nil); err != nil {
		t.Fatal(err)
	}
	if err := ValidateDecl([]byte(target), nil); err == nil {
		t.Fatal("unresolved reference accepted")
	}
	again, err := ExpandNodeRefs(raw, "team", "consumer", nil)
	if err != nil || !bytes.Equal(again, raw) {
		t.Fatal("snapshot depends on source")
	}
	for _, r := range [][2]string{{"global", "other"}, {"#check", "#missing"}, {"Revision: 3", "Revision: 4"}, {"blocked", "discard"}, {"name: audit", "op: replace"}, {"global/library", "team/consumer"}} {
		if _, err := ExpandNodeRefs([]byte(strings.Replace(target, r[0], r[1], 1)), "team", "consumer", lookup); err == nil {
			t.Fatal(r)
		}
	}
}

func TestNodeRefSixUnits(t *testing.T) {
	for _, decl := range []string{"unit: agent", "unit: service, service: tester", "unit: gate", "unit: nodeExecute, nodeExecute: NodeExecuteOps/global/test, op: run", "unit: connectops, connector: test, op: run", "unit: workflow, workflow: Workflow/global/test"} {
		src := "spec: {designRef: example/library.md, phases: [{name: step, " + decl + "}], transitions: [{from: step, on: advance, to: Done}]}"
		caller := []byte("spec: {phases: [{name: reuse, nodeRef: Workflow/global/testlib#step, nodeRevision: 1}, Done], transitions: [{from: reuse, on: advance, to: Done}]}")
		expanded, err := ExpandNodeRefs(caller, "app", "task", func(string, string, int64) ([]byte, error) { return []byte(src), nil })
		if err != nil {
			t.Fatal(decl, err)
		}
		if err := ValidateDecl(expanded, nil); err != nil {
			t.Fatal(decl, err)
		}
		spec := DocsSpecs{Lookup: func(string) ([]byte, bool) { return expanded, true }}
		view := spec.ResolveSpec("task")
		if len(view.Nodes) == 0 || view.Nodes[0].Name != "reuse" || view.Nodes[0].Unit == "" {
			t.Fatal("not executable", decl)
		}
	}
}
