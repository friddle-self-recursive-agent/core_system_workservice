// supplychain415_test.go —— #415 供给端变更意图子型回归：
//
//	① 句式词表全走通（中英混排/带 workflow 名/不带名默认当前）；
//	② RouteMode 消费（declared 显式声明 + 句式自动判）；
//	③ market-lookup 动作词形（serves/关键词匹配候选）；
//	④ choose-component 询问词形（候选>1 结构化询问+默认项）；
//	⑤ plan 模板五步（component-install 钩子占位）与成对 Apply 词形；
//	⑥ 不建普通 Proposal 会话（子型零会话挂载）。
package intake

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func fakeFetch(items ...MarketItem) func(context.Context) (*MarketIndex, error) {
	return func(context.Context) (*MarketIndex, error) {
		return &MarketIndex{SchemaVersion: 1, Items: items}, nil
	}
}

// TestMatchSupplyChainChange #415 句式词形（中英混排）。
func TestMatchSupplyChainChange(t *testing.T) {
	cases := []struct {
		msg                          string
		wantOK                       bool
		wantWF, wantSlot, wantTarget string
	}{
		{"把 workflow deploy-helper 的 agent 改成 connectops-mail", true, "deploy-helper", SlotAgent, "connectops-mail"},
		{"把 deploy-helper 的 executor 换成 gh-cli", true, "deploy-helper", SlotExecutor, "gh-cli"},
		{"把工作流 deploy-helper 的执行端改成 connectops-developer", true, "deploy-helper", SlotExecutor, "connectops-developer"},
		{"将供给端改成 connectops-gh", true, "", SlotAgent, "connectops-gh"}, // 不带名=默认当前
		{"change workflow reviewer's executor to connectops-code-audit", true, "reviewer", SlotExecutor, "connectops-code-audit"},
		{"switch reviewer agent into gh-cli", true, "reviewer", SlotAgent, "gh-cli"},
		{"今天天气怎么样", false, "", "", ""},
		{"帮我提个任务修登录", false, "", "", ""},
	}
	for _, c := range cases {
		intent, ok := MatchSupplyChainChange(c.msg)
		if ok != c.wantOK {
			t.Fatalf("MatchSupplyChainChange(%q) ok=%v want %v", c.msg, ok, c.wantOK)
		}
		if !ok {
			continue
		}
		if intent.Workflow != c.wantWF || intent.Slot != c.wantSlot || intent.Target != c.wantTarget {
			t.Fatalf("MatchSupplyChainChange(%q) = %+v want wf=%q slot=%q target=%q",
				c.msg, intent, c.wantWF, c.wantSlot, c.wantTarget)
		}
	}
}

// TestRouteModeSupplyChainChange #415 RouteMode 消费：句式自动判 + declared 显式声明。
func TestRouteModeSupplyChainChange(t *testing.T) {
	mode, routed := RouteMode("", "把 workflow deploy-helper 的 agent 改成 connectops-mail", "")
	if mode != IntakeModeSupplyChainChange || routed != RoutedSupplyChain {
		t.Fatalf("句式路由失败 mode=%s routed=%s", mode, routed)
	}
	mode, routed = RouteMode(IntakeModeSupplyChainChange, "", "")
	if mode != IntakeModeSupplyChainChange || routed != RoutedSupplyChain {
		t.Fatalf("declared 声明路由失败 mode=%s routed=%s", mode, routed)
	}
	// 子型不吞既有判据面：普通聊天仍 chat-direct。
	if mode, _ := RouteMode("", "今天天气怎么样", ""); mode != IntakeModeChatDirect {
		t.Fatalf("普通句被误判为子型 mode=%s", mode)
	}
}

// TestTurnSupplyChainPlan #415 Turn 消费面：专用 plan 模板 + 不建普通 Proposal 会话。
func TestTurnSupplyChainPlan(t *testing.T) {
	eng := NewEngine(loadRealScheme(t), nil, nil, nil)
	eng.MarketFetch = fakeFetch(
		MarketItem{Name: "connectops-mail", Type: "connector", Category: "ops", Description: "邮件连接器", Serves: []string{"mail", "notify"}},
		MarketItem{Name: "connectops-gh", Type: "connector", Category: "ops", Description: "gh issue/仓库操作连接器", Serves: []string{"gh", "issue"}},
	)
	resp, err := eng.Turn(context.Background(), TurnRequest{
		Message: "把 workflow deploy-helper 的 agent 改成 mail 通知",
	})
	if err != nil {
		t.Fatalf("Turn: %v", err)
	}
	if resp.Mode != IntakeModeSupplyChainChange || resp.Routed != RoutedSupplyChain {
		t.Fatalf("mode/routed 失败: %s/%s", resp.Mode, resp.Routed)
	}
	if resp.Plan == nil {
		t.Fatal("plan 模板缺席")
	}
	// 五步模板顺序（component-install 为 #416 钩子占位）。
	wantSteps := []string{PlanStepMarketLookup, PlanStepChooseComponent, PlanStepComponentInstall,
		PlanStepWorkflowRefChange, PlanStepPairedApply}
	if len(resp.Plan.(*SupplyChangePlan).Steps) != len(wantSteps) {
		t.Fatalf("plan 步数=%d want %d", len(resp.Plan.(*SupplyChangePlan).Steps), len(wantSteps))
	}
	hookSeen := false
	for i, st := range resp.Plan.(*SupplyChangePlan).Steps {
		if st.Name != wantSteps[i] {
			t.Fatalf("plan 第 %d 步=%s want %s", i+1, st.Name, wantSteps[i])
		}
		if st.Name == PlanStepComponentInstall && !st.Hook {
			t.Fatalf("component-install 应为 #416 钩子占位（hook=true）")
		}
		if st.Hook && st.Name != PlanStepComponentInstall {
			t.Fatalf("钩子位只允许 component-install：%s", st.Name)
		}
		if st.Name == PlanStepComponentInstall {
			hookSeen = true
		}
	}
	if !hookSeen {
		t.Fatal("component-install 钩子步缺席")
	}
	// ref 改写意图 + 成对 Apply 词形。
	if len(resp.Plan.(*SupplyChangePlan).RefChanges) != 1 || resp.Plan.(*SupplyChangePlan).RefChanges[0].Field != "spec.agent" ||
		resp.Plan.(*SupplyChangePlan).RefChanges[0].Name != "deploy-helper" || resp.Plan.(*SupplyChangePlan).RefChanges[0].Kind != "Workflow" {
		t.Fatalf("refChanges 词形失败: %+v", resp.Plan.(*SupplyChangePlan).RefChanges)
	}
	if len(resp.Plan.(*SupplyChangePlan).ApplyPair) != 2 {
		t.Fatalf("成对 Apply 词形失败: %+v", resp.Plan.(*SupplyChangePlan).ApplyPair)
	}
	// 不建普通 Proposal 会话（子型零会话挂载）。
	if resp.SessionID != "" {
		t.Fatalf("子型不应建会话 sid=%q", resp.SessionID)
	}
	if n := len(eng.ListSessions()); n != 0 {
		t.Fatalf("子型挂载了 %d 个会话（应零挂载）", n)
	}
}

// TestTurnSupplyChainMarketLookupCandidates #415 market-lookup 词形：serves/关键词匹配；
// 候选>1 出 choose-component 询问（列表+默认项）；零命中=诚实缺席。
func TestTurnSupplyChainMarketLookupCandidates(t *testing.T) {
	eng := NewEngine(loadRealScheme(t), nil, nil, nil)
	eng.MarketFetch = fakeFetch(
		MarketItem{Name: "connectops-mail", Type: "connector", Description: "邮件通知连接器", Serves: []string{"mail", "notify"}},
		MarketItem{Name: "connectops-gh", Type: "connector", Description: "gh 连接器", Serves: []string{"gh"}},
		MarketItem{Name: "builtin-devops-core", Type: "template", Description: "主流程模板", Serves: []string{"devops"}},
	)
	// 候选>1：gh/邮件 意图各命中一个候选（serves+关键词）。
	resp, err := eng.Turn(context.Background(), TurnRequest{Message: "把 workflow x 的 agent 改成 gh 邮件"})
	if err != nil {
		t.Fatalf("Turn: %v", err)
	}
	if len(resp.Plan.(*SupplyChangePlan).Candidates) == 0 {
		t.Fatal("候选空——serves/关键词匹配未生效")
	}
	if resp.Plan.(*SupplyChangePlan).Ask == nil {
		t.Fatal("候选>1 应出 choose-component 询问词形")
	}
	if resp.Plan.(*SupplyChangePlan).Ask.Default == "" || len(resp.Plan.(*SupplyChangePlan).Ask.Options) != len(resp.Plan.(*SupplyChangePlan).Candidates) {
		t.Fatalf("询问词形失败: default=%q options=%d", resp.Plan.(*SupplyChangePlan).Ask.Default, len(resp.Plan.(*SupplyChangePlan).Ask.Options))
	}
	if !resp.Plan.(*SupplyChangePlan).Candidates[0].Default {
		t.Fatal("默认项=列表首位（Default 标记缺席）")
	}
	// 最高分候选=默认项（本次词形里 connectops-gh serves+名称双命中分最高）。
	if resp.Plan.(*SupplyChangePlan).Ask.Default != resp.Plan.(*SupplyChangePlan).Candidates[0].Name {
		t.Fatalf("默认项应=最高分候选，得到 %s", resp.Plan.(*SupplyChangePlan).Ask.Default)
	}

	// 零命中：诚实缺席词形（不编造候选）。
	eng.MarketFetch = fakeFetch(MarketItem{Name: "connectops-mail", Description: "邮件", Serves: []string{"mail"}})
	resp2, err := eng.Turn(context.Background(), TurnRequest{Message: "把 workflow x 的 executor 改成 区块链挖矿"})
	if err != nil {
		t.Fatalf("Turn 2: %v", err)
	}
	if len(resp2.Plan.(*SupplyChangePlan).Candidates) != 0 || resp2.Plan.(*SupplyChangePlan).Ask != nil {
		t.Fatalf("零命中不应出候选/询问: %+v", resp2.Plan)
	}
	if !strings.Contains(resp2.Reply, "无候选") {
		t.Fatalf("零命中回复词缺席: %s", resp2.Reply)
	}

	// 拉取失败：词形照出，Note 如实（不冒充候选）。
	eng.MarketFetch = func(context.Context) (*MarketIndex, error) { return nil, errors.New("网络不可达") }
	resp3, err := eng.Turn(context.Background(), TurnRequest{Message: "把 workflow x 的 agent 改成 gh-cli"})
	if err != nil {
		t.Fatalf("Turn 3: %v", err)
	}
	if len(resp3.Plan.(*SupplyChangePlan).Candidates) != 0 || !strings.Contains(resp3.Plan.(*SupplyChangePlan).Note, "网络不可达") {
		t.Fatalf("拉取失败词形失败: %+v", resp3.Plan)
	}
}

// TestTurnSupplyChainDeclaredIncomplete #415 declared 声明但句式不完整 → 询问词形，不建会话。
func TestTurnSupplyChainDeclaredIncomplete(t *testing.T) {
	eng := NewEngine(loadRealScheme(t), nil, nil, nil)
	resp, err := eng.Turn(context.Background(), TurnRequest{Mode: IntakeModeSupplyChainChange, Message: "改成 gh-cli"})
	if err != nil {
		t.Fatalf("Turn: %v", err)
	}
	if resp.Mode != IntakeModeSupplyChainChange {
		t.Fatalf("mode=%s", resp.Mode)
	}
	if resp.SessionID != "" || !strings.Contains(resp.Reply, "句式") {
		t.Fatalf("不完整句式应询问且零会话挂载: sid=%q reply=%s", resp.SessionID, resp.Reply)
	}
}
