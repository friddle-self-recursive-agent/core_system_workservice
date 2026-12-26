package lifecycle

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func TestSystemTreeBuildDepthAndValidator(t *testing.T) {
	registered := map[string]bool{}
	parents := map[string]string{}
	chain := []string{"root", "c2", "c3", "c4", "c5", "c6"}
	for i, name := range chain {
		registered[name] = true
		if i > 0 {
			parents[name] = chain[i-1]
		}
	}
	tree := buildSystemTree(parents, registered, 6)
	if len(tree.Warnings) != 0 || tree.Depth("c6") != 6 || tree.Subtree("root")[5] != "c6" {
		t.Fatalf("six-level tree=%+v depth=%d", tree.Warnings, tree.Depth("c6"))
	}
	if !tree.Contains("root", "c6") || tree.Contains("c6", "root") || tree.ParentOf("c2") != "root" {
		t.Fatalf("tree ancestry: %+v", tree)
	}

	read := func() (map[string]string, map[string]bool, error) {
		return map[string]string{"c2": "root", "c3": "c2", "c4": "c3", "c5": "c4", "c6": "c5"},
			map[string]bool{"root": true, "c2": true, "c3": true, "c4": true, "c5": true, "c6": true}, nil
	}
	raw := func(name, parent string) []byte {
		return []byte("apiVersion: core/v1\nkind: ServiceDesc\nmetadata: {name: " + name + ", scope: " + name + "}\nspec: {parent: " + parent + "}\n")
	}
	if err := SystemTreeValidator(read, 6)(raw("c7", "c6")); err == nil || !strings.Contains(err.Error(), "最大层级 6") {
		t.Fatalf("depth limit not enforced: %v", err)
	}
	if err := SystemTreeValidator(read, 7)(raw("c7", "c6")); err != nil {
		t.Fatalf("configured depth rejected: %v", err)
	}
	if err := SystemTreeValidator(read, 6)(raw("c6", "c6")); err == nil || !strings.Contains(err.Error(), "自身") {
		t.Fatalf("self parent accepted: %v", err)
	}
	if err := SystemTreeValidator(read, 6)(raw("c7", "missing")); err == nil || !strings.Contains(err.Error(), "未登记") {
		t.Fatalf("missing parent accepted: %v", err)
	}
	if err := SystemTreeValidator(read, 6)(raw("root", "c6")); err == nil || !strings.Contains(err.Error(), "循环") {
		t.Fatalf("cycle accepted: %v", err)
	}
	over := buildSystemTree(map[string]string{"c2": "root", "c7": "c6", "c6": "c5", "c5": "c4", "c4": "c3", "c3": "c2"}, map[string]bool{
		"root": true, "c2": true, "c3": true, "c4": true, "c5": true, "c6": true, "c7": true,
	}, 6)
	if len(over.Warnings) == 0 || !strings.Contains(strings.Join(over.Warnings, "；"), "超过上限 6") {
		t.Fatalf("over-depth warning missing: %+v", over.Warnings)
	}
	cyclic := buildSystemTree(map[string]string{"a": "b", "b": "a"}, map[string]bool{"a": true, "b": true}, 6)
	if len(cyclic.Warnings) == 0 || cyclic.ParentOf("a") != "" || cyclic.ParentOf("b") == "" {
		t.Fatalf("cycle not broken deterministically: %+v", cyclic)
	}
}

func TestSystemTreeInheritanceHelpers(t *testing.T) {
	ctx, r, read := fixture(t)
	put(t, ctx, r,
		Body("ServiceDesc", "team", "team", Map{"goalRef": "team/docs/goal.md", "descRef": "team/docs/desc.md"}, nil, 0),
		Body("ServiceDesc", "mid", "mid", Map{"goalRef": "mid/docs/goal.md", "descRef": "mid/docs/desc.md", "parent": "team"}, nil, 0),
		Body("ServiceDesc", "leaf", "leaf", Map{"goalRef": "leaf/docs/goal.md", "descRef": "leaf/docs/desc.md", "parent": "mid"}, nil, 0),
		Body("ServiceDesc", "other", "other", Map{"goalRef": "other/docs/goal.md", "descRef": "other/docs/desc.md"}, nil, 0),
		Body("RuleScheme", "team", SyncFlowPolicyName, Map{"enabled": true, "syncFlow": Map{"maxSyncing": 3}}, nil, 0),
		Body("RuleScheme", "mid", SyncFlowPolicyName, Map{"enabled": true, "syncFlow": Map{"maxSyncing": 2}}, nil, 0),
		Body("RuleScheme", "leaf", SyncFlowPolicyName, Map{"enabled": true, "syncFlow": Map{"maxSyncing": 1}}, nil, 0),
		Body("Workflow", "team", "deploy", Map{"enabled": true, "planStages": Map{"development": Map{"stage": "development"}}}, nil, 0),
	)
	g := read()
	if got := g.ScopeChain("leaf"); len(got) != 4 || got[0] != "leaf" || got[1] != "mid" || got[2] != "team" || got[3] != "global" {
		t.Fatalf("scope chain=%v", got)
	}
	if g.SyncFlowPolicy("leaf").MaxSyncing != 1 || g.SyncFlowPolicy("mid").MaxSyncing != 2 || g.SyncFlowPolicy("team").MaxSyncing != 3 || g.SyncFlowPolicy("other") != nil {
		t.Fatalf("sync policy inheritance: leaf=%v mid=%v team=%v other=%v", g.SyncFlowPolicy("leaf"), g.SyncFlowPolicy("mid"), g.SyncFlowPolicy("team"), g.SyncFlowPolicy("other"))
	}
	w := g.Index["Workflow/team/deploy"]
	if !g.AcceptsWorkflow("leaf", w) || !g.AcceptsWorkflow("mid", w) || g.AcceptsWorkflow("other", w) {
		t.Fatalf("workflow subtree acceptance: leaf=%v mid=%v other=%v", g.AcceptsWorkflow("leaf", w), g.AcceptsWorkflow("mid", w), g.AcceptsWorkflow("other", w))
	}
	choice, ok := g.StageWorkflow("leaf", schemelib.StageKindDevelopment)
	if !ok || choice.Scope != "team" || len(choice.Refs) != 1 || choice.Refs[0] != "Workflow/team/deploy" {
		t.Fatalf("stage workflow choice=%+v ok=%v", choice, ok)
	}
	if g.SameSystemTree("leaf", "other") || !g.SameSystemTree("leaf", "mid") || g.SameSystemTree("mid", "other") {
		t.Fatalf("same tree: leaf-mid=%v mid-other=%v", g.SameSystemTree("leaf", "mid"), g.SameSystemTree("mid", "other"))
	}
	tree := g.SystemTree
	if tree.Depth("leaf") != 3 || len(tree.Descendants("team")) != 2 {
		t.Fatalf("system tree=%+v", tree)
	}
}

func TestGraphAggregateStateRollsUpChildren(t *testing.T) {
	ctx, r, read := fixture(t)
	put(t, ctx, r,
		Body("ServiceDesc", "team", "team", Map{"workflowScope": "team"}, nil, 0),
		Body("ServiceDesc", "mid", "mid", Map{"workflowScope": "mid", "parent": "team"}, nil, 0),
		Body("ServiceDesc", "leaf", "leaf", Map{"workflowScope": "leaf", "parent": "mid"}, nil, 0),
	)
	mk := func(system, state string, seq int64) *Object {
		p := Plan{Digest: Hash(system + state + string(rune('0'+seq))), Operation: "state", Target: system,
			Loop: &SystemLoop{System: system, State: state, Sequence: seq}}
		return p.Record(system, 0)
	}
	put(t, ctx, r, mk("team", "insync", 1), mk("mid", "insync", 1), mk("leaf", "outofsync", 1))
	g := read()
	got := map[string]string{}
	for _, sys := range g.Systems {
		got[sys.Name] = sys.AggregateState
	}
	if got["leaf"] != "outofsync" || got["mid"] != "outofsync" || got["team"] != "outofsync" {
		t.Fatalf("aggregate states: %v", got)
	}
}
