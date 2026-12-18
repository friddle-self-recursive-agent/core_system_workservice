package main

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

const poolBridgeScheme = `apiVersion: core/v1
kind: Scheme
metadata: {name: t}
spec:
  version: t
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
    - {kind: Pool, builtin: true, storage: "global/pools/<name>.yaml | systems/<s>/pools/<name>.yaml", spec: {}}
    - {kind: Selector, builtin: true, storage: "global/selectors/<name>.yaml | systems/<s>/selectors/<name>.yaml", spec: {}}
    - {kind: Workflow, builtin: true, storage: "global/workflows/<name>.yaml | systems/<s>/workflows/<name>.yaml", spec: {}}
`

func TestPoolAndChatWorkflowBridgesEndToEnd(t *testing.T) {
	sch, err := scheme.Load([]byte(poolBridgeScheme))
	if err != nil {
		t.Fatalf("scheme: %v", err)
	}
	repo, err := repository.NewGit(t.TempDir(), sch, &repository.Options{})
	if err != nil {
		t.Fatalf("repo: %v", err)
	}
	defer repo.Close()

	ctx := context.Background()
	writeObj := func(kind, name, body string) {
		t.Helper()
		if _, _, err := repo.Write(ctx, &repository.Object{
			Kind: kind, Scope: "global", Name: name, Content: []byte(body),
		}, "test", ""); err != nil {
			t.Fatalf("write %s/%s: %v", kind, name, err)
		}
	}
	writeObj("Selector", "default", `apiVersion: core/v1
kind: Selector
metadata: {name: default, scope: global}
spec:
  target: agent
  filter: {healthyOnly: true}
  strategy: roundRobin
`)
	writeObj("Pool", "agent-pool-demo", `apiVersion: core/v1
kind: Pool
metadata: {name: agent-pool-demo, scope: global}
spec:
  type: Agent
  members:
    - {ref: agent/core-headless, weight: 1}
`)
	writeObj("Workflow", "pool-demo", `apiVersion: core/v1
kind: Workflow
metadata: {name: pool-demo, scope: global}
spec:
  enabled: true
  phases:
    - Idle
    - {name: run-agent, phase: Executing, unit: agent, pool: pool/agent-pool-demo, selector: selector/default}
    - Reporting
  transitions:
    - {from: Idle, on: advance, to: Executing}
    - {from: Executing, on: advance, to: Reporting}
`)

	runs := workflow.NewRunLog(&workflow.RunOptions{
		Specs:     workflow.DocsSpecs{Lookup: workflowDocLookup(repo)},
		PoolAgent: newPoolAgentBridge(repo, nil),
	})
	chatBridge := &chatWorkflowBridge{runs: runs, repo: repo}

	writeObj("Workflow", "requires-check", `apiVersion: core/v1
kind: Workflow
metadata: {name: requires-check, scope: global}
spec:
  enabled: true
  phases:
    - Idle
    - {name: prepare, phase: Analyzing, unit: nodeExecute, params: {preflightOp: preflight}}
    - Reporting
`)
	if _, why, ok := chatBridge.RunWorkflow("requires-check", "manual"); ok || !strings.Contains(why, "预检任务") || runs.State().Started != 0 {
		t.Fatal(ok, why)
	}

	// 1. 不存在的 workflow 必须诚实拒绝，不建空相位 run
	if _, reason, ok := chatBridge.RunWorkflow("no-such-wf", "test"); ok || !strings.Contains(reason, "不存在") {
		t.Fatalf("不存在的 workflow 应拒绝并报不存在，得 ok=%v reason=%q", ok, reason)
	}

	// 2. 存在且挂 pool 的 workflow：通过 chatBridge 触发并由 poolAgentBridge 选中 core-headless
	runID, reason, ok := chatBridge.RunWorkflow("pool-demo", "chat:sess-1 跑个workflow pool-demo")
	if !ok || runID <= 0 {
		t.Fatalf("触发 pool-demo 失败: ok=%v runID=%d reason=%q", ok, runID, reason)
	}
	got := runs.State().Runs
	if len(got) != 1 || got[0].Agent != "core-headless" {
		t.Fatalf("期望 run.Agent=core-headless，得 %+v", got)
	}
}
