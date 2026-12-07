// fanout340d_probe_test.go —— #340 三段闭环实证（真实生产链词形只读探针）：链数据
// 实读自生产 rt_run_records（2026-12-07 16:30 DB 快照）——run 28712 ← dedup
// fanout:28700:ref-dev-flow；28700-28696 均为 loop apply run（involved=
// ConnectorOps/global/core-system-developer-loop 自引用）。壳项词形=28712 会话
// briefing.planItem 原文（第 10-12 次同型 blocked 实证）。断言归一面产出非空 action。
package main

import (
	"encoding/json"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func Test340RealChainProbeNoAnchorDefer(t *testing.T) {
	chain := map[int64]workflow.RunRecord{
		28700: {Run: 28700, Involved: "ConnectorOps/global/core-system-developer-loop", ParentRun: 28699},
		28699: {Run: 28699, Involved: "ConnectorOps/global/core-system-developer-loop", ParentRun: 28698},
		28698: {Run: 28698, Involved: "ConnectorOps/global/core-system-developer-loop", ParentRun: 28697},
		28697: {Run: 28697, Involved: "ConnectorOps/global/core-system-developer-loop", ParentRun: 28696},
		28696: {Run: 28696, Involved: "ConnectorOps/global/core-system-developer-loop", ParentRun: 28680},
		28680: {Run: 28680, Involved: "Workflow/global/core-system-developer-loop"},
	}
	lookup := func(id int64) (workflow.RunRecord, bool) { r, ok := chain[id]; return r, ok }
	memo := workflow.NewRunMemo()
	b := &fanoutBridge{memo: memo, lookup: lookup}
	parent := chain[28700]
	shell := fanItem{Key: "ref-dev-flow", Involved: "ConnectorOps/global/core-system-developer-loop",
		Title:  "父 run 触发目标（ConnectorOps/global/core-system-developer-loop）",
		Reason: "嵌套引用链无独立计划实体——按 involved 锚执行"}
	memo.Set(parent.Run, "planItems", []fanItem{shell})
	specs := b.LaunchChildRuns(parent, workflow.NodeView{})
	if len(specs) != 1 {
		t.Fatalf("应扇出 1 项，实际 %d", len(specs))
	}
	j, _ := json.Marshal(specs[0].Payload)
	t.Logf("dispatch spec.Key=%s involved=%s payload=%s", specs[0].Key, specs[0].Involved, j)
	if v, _ := specs[0].Payload["action"].(string); v != "defer" {
		t.Fatalf("派发面 action 应=defer，实际 payload=%s", j)
	}
	b.NestedChildStarted(parent, 28799, workflow.ChildRunSpec{Key: "ref-dev-flow"})
	pi := memo.GetMap(28799, "planItem")
	pj, _ := json.Marshal(pi)
	t.Logf("bind child 28799 planItem=%s", pj)
	if v, _ := pi["action"].(string); v != "defer" {
		t.Fatalf("绑定面 action 应=defer，实际 %s", pj)
	}
}
