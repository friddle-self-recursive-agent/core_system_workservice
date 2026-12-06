// nested_spawn_gate291_test.go —— #291 根因①占位短路：AllowNestedSpawn 派发前裁决
// （真计划放行 / Repository 锚回退放行 / 无锚拒绝 / 无账不误伤）。
package main

import (
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestAllowNestedSpawn291Verdicts(t *testing.T) {
	repo := "Repository/global/core_system_workservice#291"
	mk := func() *workflow.RunMemo { return workflow.NewRunMemo() }

	// ① 真计划在册=放行。
	m1 := mk()
	m1.Set(10, "planItems", []any{map[string]any{"key": "291", "involved": repo}})
	b1 := &fanoutBridge{memo: m1}
	if ok, cause := b1.AllowNestedSpawn(workflow.RunRecord{Run: 10, Involved: "Workflow/global/dev-loop"}, workflow.ChildRunSpec{Key: "ref:dev-flow"}); !ok || cause != "" {
		t.Fatalf("真计划应放行: ok=%v cause=%q", ok, cause)
	}

	// ② 无计划但 involved 本身是 Repository 锚=单 issue 直触发合法回退，放行。
	b2 := &fanoutBridge{memo: mk()}
	if ok, _ := b2.AllowNestedSpawn(workflow.RunRecord{Run: 11, Involved: repo}, workflow.ChildRunSpec{Key: "ref:dev-flow"}); !ok {
		t.Fatalf("Repository 锚回退应放行")
	}

	// ③ 无计划且上溯 4 层无 Repository 锚=拒绝派发，cause 带 run 号与现状词形。
	m3 := mk()
	m3.Set(20, "planItem", map[string]any{"involved": "Proposal/global/audit-fix"}) // 上溯层非锚
	m3.Set(20, "parentRun", int64(19))
	m3.Set(21, "parentRun", int64(20)) // 子链→中间层→触发层
	b3 := &fanoutBridge{memo: m3}
	ok, cause := b3.AllowNestedSpawn(workflow.RunRecord{Run: 21, Involved: "Workflow/global/dev-loop"}, workflow.ChildRunSpec{Key: "ref:dev-flow"})
	if ok {
		t.Fatalf("非 Repository 锚应拒绝派发")
	}
	if !strings.Contains(cause, "run=21") || !strings.Contains(cause, "Proposal/global/audit-fix") {
		t.Fatalf("cause 应带 run 号与上溯现状词形: %q", cause)
	}

	// ④ 无账可查=不误伤（维持现状放行）。
	if ok, _ := (&fanoutBridge{}).AllowNestedSpawn(workflow.RunRecord{Run: 22}, workflow.ChildRunSpec{Key: "ref:x"}); !ok {
		t.Fatalf("memo=nil 应放行不误伤")
	}

	// ⑤ 上溯第 2 层取到 Repository 锚=放行（多级嵌套链真锚可回补）。
	m5 := mk()
	m5.Set(31, "planItem", map[string]any{"involved": repo})
	m5.Set(31, "parentRun", int64(30))
	m5.Set(32, "parentRun", int64(31)) // 子链父锚在账（NestedChildStarted 绑定）
	b5 := &fanoutBridge{memo: m5}
	if ok, _ := b5.AllowNestedSpawn(workflow.RunRecord{Run: 32, Involved: "Workflow/global/dev-loop"}, workflow.ChildRunSpec{Key: "ref:dev-flow"}); !ok {
		t.Fatalf("多级上溯得真锚应放行")
	}
}

// ⑥ 2026-12-06 用户令「一堆 subagent 停下来的。启动吧」：非 Repository 锚但锚对象真实在册
// （根因② objectSpecBrief 能内联真实背景）=放行；锚对象不在册=真占位仍拒绝。
func TestAllowNestedSpawn291ObjectAnchor(t *testing.T) {
	// ConnectorOps/global/dev-loop 在册 → 放行。
	b1 := &fanoutBridge{memo: workflow.NewRunMemo(), repo: &fakeSpec291Repo{objs: map[string]*repository.Object{
		"ConnectorOps/global/dev-loop": {Kind: "ConnectorOps", Scope: "global", Name: "dev-loop"},
	}}}
	if ok, cause := b1.AllowNestedSpawn(workflow.RunRecord{Run: 40, Involved: "ConnectorOps/global/dev-loop"}, workflow.ChildRunSpec{Key: "ref:dev-flow"}); !ok || cause != "" {
		t.Fatalf("锚对象在册应放行: ok=%v cause=%q", ok, cause)
	}
	// 同词形但对象不在册 → 拒绝（真占位），cause 注明「锚对象不在册」。
	b2 := &fanoutBridge{memo: workflow.NewRunMemo(), repo: &fakeSpec291Repo{objs: map[string]*repository.Object{}}}
	ok, cause := b2.AllowNestedSpawn(workflow.RunRecord{Run: 41, Involved: "ConnectorOps/global/dev-loop"}, workflow.ChildRunSpec{Key: "ref:dev-flow"})
	if ok {
		t.Fatalf("锚对象不在册应拒绝")
	}
	if !strings.Contains(cause, "锚对象不在册") {
		t.Fatalf("cause 应注明锚缺席: %q", cause)
	}
}
