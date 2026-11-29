// object_related_test.go —— #16 对象页关联面回归：taskRow 投影必须携带 spec.agent /
// ownerRefs / 文本 hay（此前投影丢弃导致 Agent 对象页相关任务恒零），runsSummary 必须
// 携带 run.Agent（involved=被涉对象，agent=执行者——正交维度）。
package apiserver

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestTaskRowOfRelatedProjection(t *testing.T) {
	raw := []byte(`apiVersion: core/v1
kind: Task
metadata:
  name: impl-issue-16
  scope: global
  ownerRefs: [{kind: Agent, name: core-headless}]
spec:
  title: 实现对象页断链修复
  summary: 补 spec.agent 投影
  source: gh-issue-trigger
  sourceRef: issue/16
  agent: core-headless
  ownerRefs: [{kind: Agent, scope: global, name: core-headless}]
status:
  phase: canceled
  agentSession: self-recursive-core/impl-issue-16
  lastAction: 取消实现
`)
	row := taskRowOf("impl-issue-16", "global", 7, raw)
	if row.Spec.Agent != "core-headless" || row.Agent != "core-headless" {
		t.Fatalf("spec.agent 顶层/嵌套双词形均需回投：%+v", row)
	}
	if len(row.Spec.OwnerRefs) != 2 || row.OwnerRefs[0] != "global/core-headless" {
		t.Fatalf("ownerRefs（metadata+spec 归一）需回投：%+v", row.OwnerRefs)
	}
	if row.Spec.Title != "实现对象页断链修复" || row.Spec.Summary == "" || row.Spec.Source == "" || row.Spec.SourceRef != "issue/16" {
		t.Fatalf("文本 hay 四字段需回投：%+v", row.Spec)
	}
	if row.Phase != "canceled" || row.AgentSession != "self-recursive-core/impl-issue-16" {
		t.Fatalf("status 投影不得回退：%+v", row)
	}
	// 解析失败=零值诚实行（不编造关联）。
	bad := taskRowOf("broken", "global", 1, []byte("::: not a task"))
	if bad.Agent != "" || len(bad.OwnerRefs) != 0 {
		t.Fatalf("不可解析对象不得产出关联字段：%+v", bad)
	}
}

func TestRunsSummaryCarriesExecutorAgent(t *testing.T) {
	runs := workflow.RunState{
		Runs: []workflow.RunRecord{
			{Run: 7, Workflow: "gh-issue-trigger", Phase: "running", Status: "running",
				Involved: "Task/global/issue-16", Agent: "core-headless"},
		},
	}
	rows := runsSummary(runs)
	recent, ok := rows["recent"].([]map[string]any)
	if !ok || len(recent) != 1 {
		t.Fatalf("recent 投影缺席：%v", rows)
	}
	if recent[0]["agent"] != "core-headless" {
		t.Fatalf("执行者 agent 需与 involved 正交投影：%v", recent[0])
	}
	if recent[0]["involved"] != "Task/global/issue-16" {
		t.Fatalf("被涉对象 involved 不得被 agent 覆盖：%v", recent[0])
	}
}
