// fanout340c_pseudo_normalize_test.go —— #340 三段回归（计划面伪锚归一）：二段只盖
// NestedChildStarted 绑定面，而 run 28705-28712 世代实证壳项经由 fanout 派发面
// （dedup_key=fanout:<parent>:ref-dev-flow）原样下发——键=ref-dev-flow 伪锚、action/
// surface 全空、involved=ConnectorOps 自引用，子链会话第 10-12 次同型 blocked。
// 回归点：①派发面壳项+父链含真锚 → 注入实体且键归一整型 issue 号；②派发面壳项+全链
// 无锚 → action=defer 明确口径项（不阻断）；③绑定面无计划回退+全链无锚 → 同款 defer
// （二段「必然上溯得了真锚」前提证伪面）；④真计划/真实体零翻转。
package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// Test340FanoutPseudoShellAnchorInject 派发面壳项+父链含 Repository 锚 → 实体注入、
// involved 归位真锚、键归一整型 issue 号（briefing.planItem 拿到非空 action/实体）。
func Test340FanoutPseudoShellAnchorInject(t *testing.T) {
	body := "## 现象\n派发面伪锚壳项。\n## 验收\n- planItem.action=fix"
	srv := withGHAPITestBase(t, func(w http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/issues/340") {
			_ = json.NewEncoder(w).Encode(map[string]string{
				"title": "fix(workflow): 派发面伪锚归一", "body": body})
			return
		}
		http.NotFound(w, req)
	})
	defer srv.Close()
	memo := workflow.NewRunMemo()
	b := &fanoutBridge{memo: memo, repo: fake321Docs(), lookup: anchorRuns340(map[int64]workflow.RunRecord{
		50: {Run: 50, Involved: "ConnectorOps/global/core-system-developer-loop", ParentRun: 49},
		49: {Run: 49, Involved: "Repository/global/core_system_workservice#340"},
	})}
	memo.Set(50, "planItems", []fanItem{{Key: "ref-dev-flow", Involved: "ConnectorOps/global/core-system-developer-loop"}})
	specs := b.LaunchChildRuns(workflow.RunRecord{Run: 50, Involved: "ConnectorOps/global/core-system-developer-loop"}, workflow.NodeView{})
	if len(specs) != 1 {
		t.Fatalf("应扇出 1 项，实际 %d", len(specs))
	}
	if specs[0].Key != "340" {
		t.Fatalf("派发键应归一为整型 issue 号 340，实际 %q", specs[0].Key)
	}
	if specs[0].Involved != "Repository/global/core_system_workservice#340" {
		t.Fatalf("派发 involved 应归位真锚，实际 %q", specs[0].Involved)
	}
	if v, _ := specs[0].Payload["action"].(string); v != "fix" {
		t.Fatalf("派发 payload action 应=fix，实际 %v", specs[0].Payload["action"])
	}
	if v, _ := specs[0].Payload["number"].(float64); int64(v) != 340 {
		t.Fatalf("派发 payload number 应=340，实际 %v", specs[0].Payload["number"])
	}
}

// Test340FanoutPseudoShellNoAnchorDefer 派发面壳项+全链无锚 → action=defer 明确口径项
// （reason 写明无 Repository 锚与 skip 口径）——不再留空壳派发。
func Test340FanoutPseudoShellNoAnchorDefer(t *testing.T) {
	srv := withGHAPITestBase(t, func(w http.ResponseWriter, req *http.Request) {
		t.Error("无锚链不应发起 gh 直读")
		http.NotFound(w, req)
	})
	defer srv.Close()
	memo := workflow.NewRunMemo()
	b := &fanoutBridge{memo: memo, repo: fake321Docs(), lookup: anchorRuns340(map[int64]workflow.RunRecord{
		60: {Run: 60, Involved: "ConnectorOps/global/core-system-developer-loop", ParentRun: 59},
		59: {Run: 59, Involved: "Workflow/global/core-system-developer-loop", ParentRun: 58},
		58: {Run: 58, Involved: "ConnectorOps/global/core-system-developer-loop"},
	})}
	memo.Set(60, "planItems", []fanItem{{Key: "ref-dev-flow", Involved: "ConnectorOps/global/core-system-developer-loop"}})
	specs := b.LaunchChildRuns(workflow.RunRecord{Run: 60, Involved: "ConnectorOps/global/core-system-developer-loop"}, workflow.NodeView{})
	if len(specs) != 1 {
		t.Fatalf("应扇出 1 项，实际 %d", len(specs))
	}
	if v, _ := specs[0].Payload["action"].(string); v != "defer" {
		t.Fatalf("无锚壳项派发 payload action 应=defer，实际 %v", specs[0].Payload["action"])
	}
	if r, _ := specs[0].Payload["reason"].(string); !strings.Contains(r, "无 Repository") || !strings.Contains(r, "skip") {
		t.Fatalf("派发 reason 应写明无 Repository 锚与 skip 口径，实际 %q", r)
	}
	if specs[0].Involved != "ConnectorOps/global/core-system-developer-loop" {
		t.Fatalf("无锚 involved 应保持现状词形，实际 %q", specs[0].Involved)
	}
}

// Test340NestedFallbackNoAnchorDefer 绑定面无计划回退+全链无锚（锚对象在册放行后的
// 证伪面——二段注释前提「必然上溯得了真锚」不成立）→ action=defer 明确口径项。
func Test340NestedFallbackNoAnchorDefer(t *testing.T) {
	srv := withGHAPITestBase(t, func(w http.ResponseWriter, req *http.Request) {
		t.Error("无锚链不应发起 gh 直读")
		http.NotFound(w, req)
	})
	defer srv.Close()
	memo := workflow.NewRunMemo()
	b := &fanoutBridge{memo: memo, repo: fake321Docs(), lookup: anchorRuns340(map[int64]workflow.RunRecord{
		70: {Run: 70, Involved: "ConnectorOps/global/core-system-developer-loop", ParentRun: 69},
		69: {Run: 69, Involved: "ConnectorOps/global/core-system-developer-loop", ParentRun: 68},
		68: {Run: 68, Involved: "Workflow/global/builtin-devops-core"},
	})}
	b.NestedChildStarted(workflow.RunRecord{Run: 70, Involved: "ConnectorOps/global/core-system-developer-loop"}, 71,
		workflow.ChildRunSpec{Key: "ref-dev-flow"})
	pi := memo.GetMap(71, "planItem")
	if pi == nil {
		t.Fatal("planItem 应绑定在子 run 账")
	}
	if v, _ := pi["action"].(string); v != "defer" {
		t.Fatalf("无锚回退项 action 应=defer，实际 %q", v)
	}
	if r, _ := pi["reason"].(string); !strings.Contains(r, "无 Repository") {
		t.Fatalf("回退项 reason 应写明无 Repository 锚，实际 %q", r)
	}
}

// Test340RealPlanZeroFlip 真计划（action=fix 在册）经派发面归一零翻转。
func Test340RealPlanZeroFlip(t *testing.T) {
	srv := withGHAPITestBase(t, func(w http.ResponseWriter, req *http.Request) {
		t.Error("真计划路径不应发起 gh 直读")
		http.NotFound(w, req)
	})
	defer srv.Close()
	memo := workflow.NewRunMemo()
	b := &fanoutBridge{memo: memo, repo: fake321Docs(), lookup: anchorRuns340(map[int64]workflow.RunRecord{
		80: {Run: 80, Involved: "Repository/global/core_system_workservice#340"},
	})}
	real := fanItem{Key: "337", Involved: "Repository/global/core_system_workservice#337",
		Action: "fix", Surface: "engine", Title: "既有真计划项"}
	memo.Set(80, "planItems", []fanItem{real})
	specs := b.LaunchChildRuns(workflow.RunRecord{Run: 80, Involved: "Repository/global/core_system_workservice#340"}, workflow.NodeView{})
	if len(specs) != 1 {
		t.Fatalf("应扇出 1 项，实际 %d", len(specs))
	}
	if specs[0].Key != "337" || specs[0].Payload["title"] != real.Title {
		t.Fatalf("真计划项应零翻转，实际 key=%q payload=%v", specs[0].Key, specs[0].Payload)
	}
}
