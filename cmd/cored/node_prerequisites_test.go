package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/nodeexecute"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestBootstrapModelPins(t *testing.T) {
	f, worker := accountFixture()
	const ref = "NodeExecuteOps/global/prereq"
	const work = "WorkScheme/global/prepare"
	f[work] = "{type: agentwork, prompt: decide, tools: [], stages: {s1: {action: assemble, label: inputs, outputs: [pack]}, s2: {action: execute, label: execute, outputs: [result]}, s3: {action: record, label: record, outputs: [memo]}}}"
	f[ref] = "{remote: {provider: machine}, ops: [probe], implementation: {type: bootstrap, bootstrap: {checks: [{name: worker, command: worker, install: approved}], initializer: {agentRef: Agent/global/worker, agentWorkRef: WorkScheme/global/prepare, connector: dsh, prompt: verify}}}}"
	node := workflow.NodeView{Name: "judge", Unit: "nodeExecute", PrerequisiteRef: ref, SchemeVersions: map[string]int64{"NodeExecuteOps/global/program": 3}}
	view := bindWorkflow(t.Context(), f, workflow.SpecView{Scope: "group", Nodes: []workflow.NodeView{node}})
	if view.BindingError != "" {
		t.Fatal(view.BindingError)
	}
	raw, err := json.Marshal(view.Nodes[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &node); err != nil {
		t.Fatal(err)
	}
	if len(node.SchemeVersions) != 1 || node.SchemeVersions["NodeExecuteOps/global/program"] != 3 {
		t.Fatal("overwrote executor versions")
	}
	for _, key := range []string{ref, work, worker.AgentRef, poolRef, ruleRef, accountOne, accountTwo, "ConnectorOps/global/dsh"} {
		if node.PrerequisiteVersions[key] != 1 {
			t.Fatalf("missing %s in %+v", key, node.PrerequisiteVersions)
		}
	}
	init := nodeexecute.BootstrapAgent{AgentRef: worker.AgentRef, AgentWorkRef: work, Connector: "dsh", Prompt: "verify"}
	bound, err := initializerNode(t.Context(), f, "group", node, init)
	if err != nil || bound.Op != "dsh-exec" || bound.AgentWorkRef != work || bound.SchemeVersions[poolRef] != 1 {
		t.Fatal(bound, err)
	}
	bound.SchemeVersions[poolRef]++
	if _, err := resolveWorker(t.Context(), f, "group", &bound); err == nil {
		t.Fatal("accepted a changed version")
	}
	init.Connector = "different"
	f["ConnectorOps/global/different"] = f["ConnectorOps/global/dsh"]
	if _, err := initializerNode(t.Context(), f, "group", node, init); err == nil {
		t.Fatal("accepted connector mismatch")
	}
	init.Connector = "dsh"
	init.AgentWorkRef = ""
	legacy, err := initializerNode(t.Context(), f, "group", node, init)
	if err != nil || legacy.SchemeVersions != nil || !strings.Contains(legacy.Prompt, "verify") || !strings.Contains(legacy.Prompt, "[decision:initialize]") {
		t.Fatal(legacy, err)
	}
	delete(f, work)
	if err := pinInitializer(t.Context(), f, "group", &node); err == nil {
		t.Fatal("unavailable plan accepted")
	}
}
