// fanout340b_inherit_test.go —— #340 二段回归（父链锚继承）：一段修复（4423b02d）只在
// 无计划回退路径注入，而实际部署里子项有「计划」（key=ref-dev-flow 壳项、involved=
// ConnectorOps/global/core-system-developer-loop 自引用）——绑定链照走、锚解析失败、
// 字段如实缺席，会话依旧 blocked（run 28686/28690 世代实证）。回归点：①父链含
// Repository 锚、子项 involved=ConnectorOps → 注入成功且 involved 归位真锚；②全链无锚
// → action=defer 明确口径项不编造实体（三段：不留空壳让会话 blocked 空转）；③已有真计划零翻转。
package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// anchorRuns340 测试缝：按 run 序号回投影（模拟 run 环内祖先 involved 词形）。
func anchorRuns340(m map[int64]workflow.RunRecord) func(int64) (workflow.RunRecord, bool) {
	return func(id int64) (workflow.RunRecord, bool) {
		r, ok := m[id]
		return r, ok
	}
}

// Test340ChainAnchorInheritConnectorOpsShell 父链含 Repository 锚、子项 involved=
// ConnectorOps → 壳项注入 issue 实体、子项 involved 归位真锚、键归一整型 issue 号。
func Test340ChainAnchorInheritConnectorOpsShell(t *testing.T) {
	body := "## 现象\n嵌套子项 involved 是 ConnectorOps 词形壳。\n## 验收\n- briefing planItem.action 非空\n- 分支名 agent/issue-340 合法"
	srv := withGHAPITestBase(t, func(w http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/issues/340") {
			_ = json.NewEncoder(w).Encode(map[string]string{
				"title": "fix(workflow): 嵌套链锚继承", "body": body})
			return
		}
		http.NotFound(w, req)
	})
	defer srv.Close()
	memo := workflow.NewRunMemo()
	b := &fanoutBridge{memo: memo, repo: fake321Docs(), lookup: anchorRuns340(map[int64]workflow.RunRecord{
		20: {Run: 20, Involved: "ConnectorOps/global/core-system-developer-loop", ParentRun: 19},
		19: {Run: 19, Involved: "Repository/global/core_system_workservice#340", ParentRun: 18},
	})}
	// 父 run 有「计划」——但首项是 involved=ConnectorOps 的壳项（一段修复未覆盖的路径）
	memo.Set(20, "planItems", []fanItem{{Key: "ref-dev-flow", Involved: "ConnectorOps/global/core-system-developer-loop",
		Title:  "父 run 触发目标（ConnectorOps/global/core-system-developer-loop）",
		Reason: "嵌套引用链无独立计划实体——按 involved 锚执行"}})
	b.NestedChildStarted(workflow.RunRecord{Run: 20, Involved: "ConnectorOps/global/core-system-developer-loop"}, 21,
		workflow.ChildRunSpec{Key: "ref-dev-flow"})
	pi := memo.GetMap(21, "planItem")
	if pi == nil {
		t.Fatal("planItem 应绑定在子 run 账")
	}
	if v, _ := pi["involved"].(string); v != "Repository/global/core_system_workservice#340" {
		t.Fatalf("planItem.involved 应归位父链真锚，实际 %q", v)
	}
	if v, _ := pi["action"].(string); v != "fix" {
		t.Fatalf("planItem.action 应=fix，实际 %q", v)
	}
	if v, _ := pi["surface"].(string); v == "" {
		t.Fatal("planItem.surface 应非空（issue 全文面判别）")
	}
	if v, _ := pi["key"].(string); v != "340" {
		t.Fatalf("键应归一为整型 issue 号 340，实际 %q", v)
	}
	if v, _ := pi["number"].(float64); int64(v) != 340 {
		t.Fatalf("planItem.number 应=340，实际 %v", pi["number"])
	}
	if v, _ := pi["repo"].(string); v != "core_system_workservice" {
		t.Fatalf("planItem.repo 应=core_system_workservice，实际 %q", v)
	}
	if v, _ := pi["verify"].(string); !strings.Contains(v, "planItem.action 非空") {
		t.Fatalf("planItem.verify 应含验收段原文，实际 %q", v)
	}
	if v, _ := pi["summary"].(string); !strings.Contains(v, "ConnectorOps 词形壳") {
		t.Fatalf("planItem.summary 应含正文摘要，实际 %q", v)
	}
}

// Test340NoAnchorExplicitDefer 全链无 Repository 锚 → #340 三段：不再留 action/surface
// 全空壳（会话 blocked 空转）——改写 action=defer 明确口径项（issue-judge 现行
// 「不下发也要回评」词形）；involved 保持现状词形（ConnectorOps 不作锚）、repo/number
// 不编造（#174 诚实缺席同语义）。
func Test340NoAnchorExplicitDefer(t *testing.T) {
	srv := withGHAPITestBase(t, func(w http.ResponseWriter, req *http.Request) {
		t.Error("无锚链不应发起 gh 直读")
		http.NotFound(w, req)
	})
	defer srv.Close()
	memo := workflow.NewRunMemo()
	b := &fanoutBridge{memo: memo, repo: fake321Docs(), lookup: anchorRuns340(map[int64]workflow.RunRecord{
		30: {Run: 30, Involved: "ConnectorOps/global/core-system-developer-loop", ParentRun: 29},
		29: {Run: 29, Involved: "Workflow/global/gh-issue-trigger", ParentRun: 28},
	})}
	memo.Set(30, "planItems", []fanItem{{Key: "ref-dev-flow", Involved: "ConnectorOps/global/core-system-developer-loop"}})
	b.NestedChildStarted(workflow.RunRecord{Run: 30, Involved: "ConnectorOps/global/core-system-developer-loop"}, 31,
		workflow.ChildRunSpec{Key: "ref-dev-flow"})
	pi := memo.GetMap(31, "planItem")
	if pi == nil {
		t.Fatal("planItem 仍应绑定在子 run 账")
	}
	if v, _ := pi["action"].(string); v != "defer" {
		t.Fatalf("无锚壳项应改写 action=defer（明确口径、不阻断会话），实际 %q", v)
	}
	if v, _ := pi["reason"].(string); !strings.Contains(v, "无 Repository") || !strings.Contains(v, "skip") {
		t.Fatalf("reason 应写明无 Repository 锚与 skip 口径，实际 %q", v)
	}
	if v, _ := pi["surface"].(string); v != "" {
		t.Fatalf("无锚 surface 应空（不编造），实际 %q", v)
	}
	if _, has := pi["repo"]; has {
		t.Fatal("无锚 repo 字段应缺席")
	}
	if _, has := pi["number"]; has {
		t.Fatal("无锚 number 字段应缺席")
	}
	if v, _ := pi["involved"].(string); v != "ConnectorOps/global/core-system-developer-loop" {
		t.Fatalf("无锚 involved 应保持现状词形不冒充，实际 %q", v)
	}
}

// Test340RealPlanUntouched 真计划（首项已含 Repository 锚）零翻转——锚继承不碰既有实体。
func Test340RealPlanUntouched(t *testing.T) {
	srv := withGHAPITestBase(t, func(w http.ResponseWriter, req *http.Request) {
		t.Error("真计划路径不应发起 gh 直读")
		http.NotFound(w, req)
	})
	defer srv.Close()
	memo := workflow.NewRunMemo()
	b := &fanoutBridge{memo: memo, repo: fake321Docs(), lookup: anchorRuns340(map[int64]workflow.RunRecord{
		40: {Run: 40, Involved: "ConnectorOps/global/core-system-developer-loop", ParentRun: 39},
		39: {Run: 39, Involved: "Repository/global/core_system_workservice#999"},
	})}
	real := fanItem{Key: "337", Involved: "Repository/global/core_system_workservice#337",
		Action: "fix", Surface: "engine", Title: "既有真计划项"}
	memo.Set(40, "planItems", []fanItem{real})
	b.NestedChildStarted(workflow.RunRecord{Run: 40, Involved: "ConnectorOps/global/core-system-developer-loop"}, 41,
		workflow.ChildRunSpec{Key: "337"})
	pi := memo.GetMap(41, "planItem")
	if pi == nil {
		t.Fatal("planItem 应绑定在子 run 账")
	}
	if v, _ := pi["key"].(string); v != "337" {
		t.Fatalf("真计划键应零翻转，实际 %q", v)
	}
	if v, _ := pi["involved"].(string); v != "Repository/global/core_system_workservice#337" {
		t.Fatalf("真计划 involved 应零翻转，实际 %q", v)
	}
	if v, _ := pi["surface"].(string); v != "engine" {
		t.Fatalf("真计划 surface 应零翻转，实际 %q", v)
	}
	if _, has := pi["number"]; has {
		t.Fatal("真计划路径不应追加注入字段（零翻转）")
	}
}
