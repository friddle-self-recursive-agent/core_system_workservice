package workflow

import (
	"strings"
	"testing"
	"time"
)

func TestSelectPoolMemberRoundRobinWeights(t *testing.T) {
	cands := []PoolCandidate{
		{Ref: "agent/a", Weight: 3, Healthy: true},
		{Ref: "agent/b", Weight: 1, Healthy: true},
	}
	sel := []byte("apiVersion: core/v1\nkind: Selector\nspec:\n  strategy: roundRobin\n")
	picks := map[string]int{}
	for i := 0; i < 8; i++ {
		ref, _, ok := SelectPoolMember(cands, sel, i)
		if !ok {
			t.Fatalf("round %d 选型失败", i)
		}
		picks[ref]++
	}
	if picks["agent/a"] != 6 || picks["agent/b"] != 2 {
		t.Fatalf("权重轮转 3:1 期望 a=6 b=2，得 %v", picks)
	}
}

func TestSelectPoolMemberHealthyFilter(t *testing.T) {
	cands := []PoolCandidate{
		{Ref: "agent/a", Healthy: false},
		{Ref: "agent/b", Healthy: true},
	}
	sel := nilBytes()
	ref, reason, ok := SelectPoolMember(cands, sel, 0)
	if !ok || ref != "agent/b" {
		t.Fatalf("健康过滤应选中 b，得 %q ok=%v (%s)", ref, ok, reason)
	}
	// 全不健康 → 空（fallback 语义归调用方）
	cands[1].Healthy = false
	if _, _, ok := SelectPoolMember(cands, sel, 0); ok {
		t.Fatalf("全不健康应选型失败")
	}
	// healthyOnly=false 放行不健康成员
	sel2 := []byte("spec:\n  filter: {healthyOnly: false}\n")
	if ref, _, ok := SelectPoolMember(cands, sel2, 0); !ok || ref == "" {
		t.Fatalf("healthyOnly=false 应放行，ok=%v", ok)
	}
}

func TestSelectPoolMemberMatchLabels(t *testing.T) {
	cands := []PoolCandidate{
		{Ref: "agent/ci", Healthy: true, Labels: map[string]any{"domain": "ci"}},
		{Ref: "agent/ops", Healthy: true, Labels: map[string]any{"domain": "ops"}},
	}
	sel := []byte("spec:\n  filter:\n    matchLabels: {domain: ci}\n")
	ref, _, ok := SelectPoolMember(cands, sel, 0)
	if !ok || ref != "agent/ci" {
		t.Fatalf("标签过滤应选中 ci，得 %q ok=%v", ref, ok)
	}
}

func TestSelectPoolMemberFixedAndDefault(t *testing.T) {
	cands := []PoolCandidate{{Ref: "agent/x", Healthy: true}, {Ref: "agent/y", Healthy: true}}
	sel := []byte("spec:\n  strategy: fixed\n")
	if ref, _, _ := SelectPoolMember(cands, sel, 5); ref != "agent/x" {
		t.Fatalf("fixed 应恒选首成员，得 %q", ref)
	}
	if ref, _, ok := SelectPoolMember(cands, nilBytes(), 3); !ok || ref == "" {
		t.Fatalf("空规则=缺省 roundRobin 应可选，ok=%v", ok)
	}
}

func TestDecodePoolCandidates(t *testing.T) {
	doc := []byte(`apiVersion: core/v1
kind: Pool
metadata: {name: p, scope: global}
spec:
  type: Agent
  members:
  - {ref: agent/a, weight: 2}
  - {ref: agent/b}
status:
  members:
  - {ref: agent/a, healthy: false}
`)
	cands := DecodePoolCandidates(doc)
	if len(cands) != 2 {
		t.Fatalf("候选数=%d", len(cands))
	}
	if cands[0].Ref != "agent/a" || cands[0].Weight != 2 || cands[0].Healthy {
		t.Fatalf("a 投影错：%+v", cands[0])
	}
	if cands[1].Ref != "agent/b" || cands[1].Weight != 0 || !cands[1].Healthy {
		t.Fatalf("b 投影错（无 status 行=健康缺省 true）：%+v", cands[1])
	}
}

func TestNodePoolAtAgentUnitOnly(t *testing.T) {
	nodes := []NodeView{
		{Name: "n1", Phase: "Executing", Unit: "agent", Pool: "pool/p"},
		{Name: "n2", Phase: "Executing", Unit: "service", Pool: "pool/p"},
	}
	if n, ok := nodePoolAt(nodes, "Executing"); !ok || n.Name != "n1" {
		t.Fatalf("应命中 unit=agent 节点，得 %+v ok=%v", n, ok)
	}
	if _, ok := nodePoolAt(nodes, "Reporting"); ok {
		t.Fatalf("无池节点相位不应命中")
	}
}

func nilBytes() []byte { return nil }

func TestStartRunOutcomeNodePoolSelectsAgent(t *testing.T) {
	wfYAML := []byte(`apiVersion: core/v1
kind: Workflow
metadata: {name: pool-demo, scope: global}
spec:
  enabled: true
  agent: fallback-agent
  phases:
    - Idle
    - {name: run-agent, phase: Executing, unit: agent, pool: pool/agent-pool-demo, selector: selector/default}
    - Reporting
  transitions:
    - {from: Idle, on: advance, to: Executing}
    - {from: Executing, on: advance, to: Reporting}
`)
	specs := DocsSpecs{Lookup: func(name string) ([]byte, bool) {
		if name == "pool-demo" {
			return wfYAML, true
		}
		return nil, false
	}}

	// 1. 池选成功：覆盖 workflow 级 agent 锚并写 pool-agent-select 轨迹行
	rl := NewRunLog(&RunOptions{
		Specs: specs,
		PoolAgent: PoolAgentFunc(func(pool, selector string) (string, string, bool) {
			if pool != "pool/agent-pool-demo" || selector != "selector/default" {
				t.Errorf("收到 pool=%q selector=%q", pool, selector)
			}
			return "core-headless", "strategy:roundRobin（权重轮转 agent/core-headless）", true
		}),
	})
	now := time.Now().UTC()
	out := rl.StartRunOutcome(TriggerRecord{
		Type: "ManualRun", Source: "manual", Route: "workflows/pool-demo",
		Involved: "Workflow/global/pool-demo", At: now, ReceivedAt: now,
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "pool-demo"})
	if !out.Accepted {
		t.Fatalf("应受理，得 %+v", out)
	}
	runs := rl.State().Runs
	if len(runs) != 1 || runs[0].Agent != "core-headless" {
		t.Fatalf("run.Agent 应被池选覆写为 core-headless，得 %+v", runs)
	}
	found := false
	for _, h := range runs[0].History {
		if h.On == EdgePoolAgentSelect && strings.Contains(h.Note, "core-headless") {
			found = true
		}
	}
	if !found {
		t.Fatalf("history 缺 %s 轨迹行: %+v", EdgePoolAgentSelect, runs[0].History)
	}

	// 2. 池选失败：诚实空 run.Agent + 失败轨迹注记
	rlFail := NewRunLog(&RunOptions{
		Specs: specs,
		PoolAgent: PoolAgentFunc(func(pool, selector string) (string, string, bool) {
			return "", "Pool 对象不存在：" + pool, false
		}),
	})
	out2 := rlFail.StartRunOutcome(TriggerRecord{
		Type: "ManualRun", Source: "manual", Route: "workflows/pool-demo",
		Involved: "Workflow/global/pool-demo", At: now, ReceivedAt: now,
	}, ExecutorBinding{Executor: ExecWorkflow, Target: "pool-demo"})
	if !out2.Accepted {
		t.Fatalf("应受理并留痕失败锚，得 %+v", out2)
	}
	r2 := rlFail.State().Runs[0]
	if r2.Agent != "" {
		t.Fatalf("池选失败 run.Agent 应诚实为空，得 %q", r2.Agent)
	}
	foundFail := false
	for _, h := range r2.History {
		if h.On == EdgePoolAgentSelect && strings.Contains(h.Note, "池选失败") {
			foundFail = true
		}
	}
	if !foundFail {
		t.Fatalf("池选失败 history 缺失败轨迹行: %+v", r2.History)
	}
}

func TestSelectPoolMemberInvalidFilterDefaultsToHealthy(t *testing.T) {
	cands := []PoolCandidate{{Ref: "unhealthy"}, {Ref: "healthy", Healthy: true}}
	ref, _, ok := SelectPoolMember(cands, []byte("spec: {filter: {healthyOnly: invalid}}"), 0)
	if !ok || ref != "healthy" {
		t.Fatalf("selected %q, ok=%v", ref, ok)
	}
}
