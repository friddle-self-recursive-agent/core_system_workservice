// workflow422_test.go —— #422「对话创建 workflow」对象化通路回归：
//
//	① 句式词表（中英混排/带括号目标/无目标）；
//	② RouteMode 消费（句式自动判 + declared 显式声明；不吞既有判据面——供给端变更/
//	   纠正词形/普通聊天照旧）；
//	③ Turn 消费面全链：句式 → 路由 → 建草稿会话（目标诉求进 spec/goal 字段）→
//	   plan 模板 + 对象指针；
//	④ 草稿对象留痕（GetSession 可查）+ Generate 既有通路可出 YAML（后续 Apply 面同源）。
package intake

import (
	"context"
	"strings"
	"testing"
)

// TestMatchWorkflowCreation #422 句式词形（中英混排）。
func TestMatchWorkflowCreation(t *testing.T) {
	cases := []struct {
		msg        string
		wantOK     bool
		wantGoal   string
		wantHasGoa bool
	}{
		{"我想创建一个工作流专门处理 fio-market 的 issues。判断并处理", true, "fio-market 的 issues。判断并处理", true},
		{"我想创建一个工作流（专门处理告警分派）", true, "告警分派", true},
		{"帮我新建一个 workflow 处理 PR 审查", true, "PR 审查", true},
		{"建个工作流用于夜间巡检", true, "夜间巡检", true},
		{"我想创建一个工作流", true, "", false}, // 无目标=草稿照建目标留问
		{"create a workflow for issue triage", true, "issue triage", true},
		{"把 workflow deploy-helper 的 agent 改成 connectops-mail", false, "", false}, // #415 子型不吞
		{"今天天气怎么样", false, "", false},
		{"帮我提个任务修登录", false, "", false}, // 无工作流名词不命中
	}
	for _, c := range cases {
		intent, ok := MatchWorkflowCreation(c.msg)
		if ok != c.wantOK {
			t.Fatalf("MatchWorkflowCreation(%q) ok=%v want %v", c.msg, ok, c.wantOK)
		}
		if !ok {
			continue
		}
		if intent.Goal != c.wantGoal || intent.Has != c.wantHasGoa {
			t.Fatalf("MatchWorkflowCreation(%q) = goal=%q has=%v want goal=%q has=%v",
				c.msg, intent.Goal, intent.Has, c.wantGoal, c.wantHasGoa)
		}
	}
}

// TestRouteModeWorkflowCreation #422 RouteMode 消费：句式自动判 + declared 显式声明 +
// 不吞既有判据面（供给端变更/纠正词形/普通聊天/kind 显式照旧）。
func TestRouteModeWorkflowCreation(t *testing.T) {
	mode, routed := RouteMode("", "我想创建一个工作流专门处理告警", "")
	if mode != IntakeModeWorkflowCreation || routed != RoutedWorkflowCreation {
		t.Fatalf("句式路由失败 mode=%s routed=%s", mode, routed)
	}
	mode, routed = RouteMode(IntakeModeWorkflowCreation, "", "")
	if mode != IntakeModeWorkflowCreation || routed != RoutedWorkflowCreation {
		t.Fatalf("declared 声明路由失败 mode=%s routed=%s", mode, routed)
	}
	// 子型不吞既有判据面。
	if m, r := RouteMode("", "把 workflow x 的 agent 改成 y", ""); m != IntakeModeSupplyChainChange {
		t.Fatalf("供给端变更被误判 mode=%s routed=%s", m, r)
	}
	if m, _ := RouteMode("", "这就是聊天", ""); m != IntakeModeChatDirect {
		t.Fatalf("纠正词形被误判 mode=%s", m)
	}
	if m, _ := RouteMode("", "今天天气怎么样", ""); m != IntakeModeChatDirect {
		t.Fatalf("普通句被误判 mode=%s", m)
	}
	if m, _ := RouteMode("", "随便看看文档", "Proposal"); m != IntakeModeEditDoc {
		t.Fatalf("kind 显式声明被误判 mode=%s", m)
	}
}

// TestTurnWorkflowCreationFullChain #422 全链：句式 → 路由 → 建草稿对象（目标进
// spec/goal 字段）→ plan 模板 + 对象指针 → 留痕可查 → Generate 出 YAML。
func TestTurnWorkflowCreationFullChain(t *testing.T) {
	eng := NewEngine(loadRealScheme(t), nil, nil, nil)
	ctx := context.Background()

	resp, err := eng.Turn(ctx, TurnRequest{
		Message: "我想创建一个工作流专门处理 fio-market 的 issues",
	})
	if err != nil {
		t.Fatalf("Turn: %v", err)
	}
	if resp.Mode != IntakeModeWorkflowCreation || resp.Routed != RoutedWorkflowCreation {
		t.Fatalf("mode/routed 失败: %s/%s", resp.Mode, resp.Routed)
	}
	if resp.Plan == nil || resp.Plan.(*WorkflowCreationPlan).Object == nil {
		t.Fatal("plan/对象指针缺席")
	}
	if resp.Kind != "Workflow" {
		t.Fatalf("草稿对象 kind 非目标 Workflow（#425）: %s", resp.Kind)
	}
	if resp.Fields["goal"] != "fio-market 的 issues" {
		t.Fatalf("目标诉求未进 goal 字段: %v", resp.Fields["goal"])
	}
	ptr := resp.Plan.(*WorkflowCreationPlan).Object
	if ptr.Kind != resp.Kind || ptr.SessionID != resp.SessionID || ptr.Name != resp.Name || ptr.Scope == "" {
		t.Fatalf("对象指针与会话投影不同源: %+v vs session=%s/%s/%s", ptr, resp.Kind, resp.Scope, resp.Name)
	}
	if len(resp.Plan.(*WorkflowCreationPlan).Steps) != 4 {
		t.Fatalf("plan 模板步数失败: %d", len(resp.Plan.(*WorkflowCreationPlan).Steps))
	}
	if !strings.Contains(resp.Reply, "尚未落库") {
		t.Fatalf("回复须如实注记未落库（不冒充已办）: %s", resp.Reply)
	}

	// 草稿会话留痕可查（对象化留痕面——此前 chat-direct 零留痕即此缺口）。
	rec, err := eng.GetSession(resp.SessionID)
	if err != nil {
		t.Fatalf("草稿会话留痕缺失: %v", err)
	}
	if rec.Kind != resp.Kind || rec.Fields["goal"] != "fio-market 的 issues" {
		t.Fatalf("留痕投影不同源: kind=%s goal=%v", rec.Kind, rec.Fields["goal"])
	}

	// #425 物化通路可出 Workflow YAML（GenerateWorkflow 同一会话——确认落库走同一面）。
	gen, err := eng.GenerateWorkflow(ctx, resp.SessionID, nil)
	if err != nil {
		t.Fatalf("GenerateWorkflow: %v", err)
	}
	if gen.YAML == "" || gen.Name != resp.Name || gen.Kind != "Workflow" {
		t.Fatalf("GenerateWorkflow 产物不同源: kind=%s name=%s yaml空=%v", gen.Kind, gen.Name, gen.YAML == "")
	}
	if !gen.Ok {
		t.Fatalf("GenerateWorkflow 预检未过: %+v", gen.FieldErrors)
	}
	if !strings.Contains(gen.YAML, "fio-market 的 issues") {
		t.Fatalf("YAML 未带目标诉求: %s", gen.YAML)
	}
	// #425 spec 词形（fio-market-issues 同形）：GhIssueEvent 触发 + timer + keywordMatch
	// goal 关键词 + judge 判断相位 + 回评相位。
	for _, frag := range []string{"kind: Workflow", "GhIssueEvent", "keywordMatch", "timer", "judge", "回评"} {
		if !strings.Contains(gen.YAML, frag) {
			t.Fatalf("Workflow spec 缺词形 %q: %s", frag, gen.YAML)
		}
	}
	// #425 模板示例值红线：产物不含示例词形。
	for _, bad := range []string{"深色主题", "console-operator", "WCAG"} {
		if strings.Contains(gen.YAML, bad) {
			t.Fatalf("产物含模板示例值 %q（红线）: %s", bad, gen.YAML)
		}
	}
}

// TestTurnWorkflowCreationAskGoal #422 无目标句式：草稿照建 + goal 留问（只问缺失词形）。
func TestTurnWorkflowCreationAskGoal(t *testing.T) {
	eng := NewEngine(loadRealScheme(t), nil, nil, nil)
	resp, err := eng.Turn(context.Background(), TurnRequest{Message: "我想创建一个工作流"})
	if err != nil {
		t.Fatalf("Turn: %v", err)
	}
	if resp.Mode != IntakeModeWorkflowCreation {
		t.Fatalf("mode 失败: %s", resp.Mode)
	}
	if resp.Plan == nil || resp.Plan.(*WorkflowCreationPlan).Object == nil {
		t.Fatal("无目标句式仍应建草稿对象")
	}
	if _, ok := resp.Fields["goal"]; ok {
		t.Fatalf("无目标不应编造 goal: %v", resp.Fields["goal"])
	}
	if resp.Plan.(*WorkflowCreationPlan).Note == "" || !strings.Contains(resp.Reply, "专门处理") {
		t.Fatalf("goal 留问词形缺席: note=%s reply=%s", resp.Plan.(*WorkflowCreationPlan).Note, resp.Reply)
	}
}
