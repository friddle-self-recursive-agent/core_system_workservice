// fanout340_anchor_test.go —— #340 回归：gh-issue-trigger fanout 派发的嵌套 develop
// 计划项空锚（key=ref:dev-flow、action/surface 全空）→ developer-system 会话按既有
// blocked 纪律（空锚不构成 develop 目标）诚实 blocked、fix 链零 commit。
// 回归点：①NestedChildStarted 无计划回退项实体注入（action/surface/repo/number/
// summary/verify 非空、键归一整型 issue 号）；②键卫生（ref:* 键不再原样进账）；
// ③gh 直读失败=字段如实缺席不编造；④验收段提取词形。
package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// TestRefFallback340EntityInjection 回退计划项实体注入：involved 锚
// Repository/global/core_system_workservice#340 → planItem action=fix、surface 非空、
// 键=340（分支词形 agent/issue-340 可落地）、summary/verify 注入真内容。
func TestRefFallback340EntityInjection(t *testing.T) {
	body := "## 现象\n计划项 key=ref:dev-flow，action/surface 全空。\n## 验收\n- briefing planItem.action 非空\n- 分支名 agent/issue-340 合法"
	srv := withGHAPITestBase(t, func(w http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/issues/340") {
			_ = json.NewEncoder(w).Encode(map[string]string{
				"title": "fix(gh-issue-trigger): develop 计划项空锚", "body": body})
			return
		}
		http.NotFound(w, req)
	})
	defer srv.Close()
	memo := workflow.NewRunMemo()
	b := &fanoutBridge{memo: memo, repo: fake321Docs()}
	memo.Set(6, "parentRun", int64(5))
	memo.Set(5, "planItem", map[string]any{"involved": "Repository/global/core_system_workservice#340", "key": "ref:dev-flow"}) // nestedAnchor 上溯取真锚
	b.NestedChildStarted(workflow.RunRecord{Run: 6, Involved: "Workflow/global/gh-issue-trigger"}, 7,
		workflow.ChildRunSpec{Key: "ref:dev-flow"})
	pi := memo.GetMap(7, "planItem")
	if pi == nil {
		t.Fatal("planItem 应绑定在子 run 账")
	}
	if v, _ := pi["action"].(string); v != "fix" {
		t.Fatalf("planItem.action 应=fix（非空实体），实际 %q", v)
	}
	if v, _ := pi["surface"].(string); v == "" {
		t.Fatal("planItem.surface 应非空（issue 全文面判别）")
	}
	if v, _ := pi["key"].(string); v != "340" {
		t.Fatalf("键应归一为整型 issue 号 340（agent/issue-340 可落地），实际 %q", v)
	}
	if v, _ := pi["number"].(float64); int64(v) != 340 {
		t.Fatalf("planItem.number 应=340，实际 %v", pi["number"])
	}
	if v, _ := pi["repo"].(string); v != "core_system_workservice" {
		t.Fatalf("planItem.repo 应=core_system_workservice，实际 %q", v)
	}
	if v, _ := pi["summary"].(string); !strings.Contains(v, "ref:dev-flow") {
		t.Fatalf("planItem.summary 应含正文摘要真内容，实际 %q", v)
	}
	if v, _ := pi["verify"].(string); !strings.Contains(v, "planItem.action 非空") {
		t.Fatalf("planItem.verify 应含验收段原文，实际 %q", v)
	}
	if v, _ := pi["title"].(string); !strings.Contains(v, "develop 计划项空锚") {
		t.Fatalf("planItem.title 应含 issue 标题，实际 %q", v)
	}
}

// TestRefFallback340GHUnreadableHonest gh 直读失败=实体字段如实缺席（不编造），
// 但键归一与 action=fix 仍成立（锚词形在场即可落地）。
func TestRefFallback340GHUnreadableHonest(t *testing.T) {
	srv := withGHAPITestBase(t, func(w http.ResponseWriter, req *http.Request) {
		http.NotFound(w, req) // 一律 404
	})
	defer srv.Close()
	memo := workflow.NewRunMemo()
	b := &fanoutBridge{memo: memo, repo: fake321Docs()}
	memo.Set(8, "planItem", map[string]any{"involved": "Repository/global/core_system_workservice#340"})
	b.NestedChildStarted(workflow.RunRecord{Run: 8, Involved: "Workflow/global/gh-issue-trigger"}, 9,
		workflow.ChildRunSpec{Key: "ref:dev-flow"})
	pi := memo.GetMap(9, "planItem")
	if pi == nil {
		t.Fatal("planItem 应绑定")
	}
	if v, _ := pi["key"].(string); v != "340" {
		t.Fatalf("键应仍归一为 340，实际 %q", v)
	}
	if v, _ := pi["action"].(string); v != "fix" {
		t.Fatalf("action 应=fix，实际 %q", v)
	}
	if v, _ := pi["summary"].(string); v != "" {
		t.Fatalf("gh 直读失败不应编造 summary，实际 %q", v)
	}
}

// TestRefFallback340NonIssueAnchor 非整型 issue 锚（Proposal 词形）=原样返回（不注入不编造）。
func TestRefFallback340NonIssueAnchor(t *testing.T) {
	memo := workflow.NewRunMemo()
	b := &fanoutBridge{memo: memo, repo: &fake321Repo{objs: map[string]*repository.Object{}}}
	fb := fanItem{Key: "ref:dev-flow", Involved: "Proposal/global/thing"}
	got := b.enrichRefFallback(fb)
	if got.Action != "" || got.Key != "ref:dev-flow" {
		t.Fatalf("非 issue 锚应原样返回，实际 %+v", got)
	}
}

// TestIssueVerifySection340 验收段提取词形（「验收」标题起至下一标题止；无验收段=空词）。
func TestIssueVerifySection340(t *testing.T) {
	text := "#340 标题\n## 修法方向\n1. 注入实体\n## 验收\n- planItem 非空\n- 分支合法\n## 影响\n循环断头"
	got := issueVerifySection(text)
	if !strings.Contains(got, "planItem 非空") || strings.Contains(got, "循环断头") {
		t.Fatalf("验收段提取不符: %q", got)
	}
	if issueVerifySection("#1 概述\n正文只有散文") != "" {
		t.Fatal("无验收段应返回空词")
	}
}

// TestNestedPlanItems340KeySanitized 既有真计划在册路径零翻转（judge 项原样透传）。
func TestNestedPlanItems340KeySanitized(t *testing.T) {
	memo := workflow.NewRunMemo()
	b := &fanoutBridge{memo: memo}
	memo.Set(20, "planItems", []fanItem{{Key: "333", Action: "fix", Surface: "engine", Title: "t"}})
	b.NestedChildStarted(workflow.RunRecord{Run: 20, Involved: "Repository/global/r#333"}, 21,
		workflow.ChildRunSpec{Key: "ref:dev-flow"})
	pi := memo.GetMap(21, "planItem")
	if pi == nil {
		t.Fatal("planItem 应绑定")
	}
	if v, _ := pi["key"].(string); v != "333" {
		t.Fatalf("真计划在册应透传首项键 333，实际 %q", v)
	}
	if v, _ := pi["action"].(string); v != "fix" {
		t.Fatalf("真计划项 action 应透传，实际 %q", v)
	}
}
