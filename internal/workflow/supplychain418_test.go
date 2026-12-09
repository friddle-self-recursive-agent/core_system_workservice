package workflow

import "testing"

// #418 executor ref 词形测试：解析/fail-closed/节点投影。
func TestParseExecutorRef418(t *testing.T) {
	scope, name, err := ParseExecutorRef("provider-ops/global/connectops-codex")
	if err != nil || scope != "global" || name != "connectops-codex" {
		t.Fatalf("标准词形应解析: %v %s %s", err, scope, name)
	}
	for _, bad := range []string{"", "dsh", "provider-ops/global", "provider-ops/global/", "connector-ops/global/x"} {
		if _, _, err := ParseExecutorRef(bad); err == nil {
			t.Fatalf("%q 应拒绝（fail-closed 不猜目标）", bad)
		}
	}
}

func TestResolveExecutorRef418(t *testing.T) {
	ref := "provider-ops/global/connectops-codex"
	// 查无对象=fail-closed
	if err := ResolveExecutorRef(ref, func(string) (bool, string) { return false, "" }); err == nil {
		t.Fatal("查无对象应拒绝")
	}
	// 在册=过
	if err := ResolveExecutorRef(ref, func(string) (bool, string) { return true, "" }); err != nil {
		t.Fatalf("在册应过: %v", err)
	}
	// 词形错=拒绝（解析器在也不救）
	if err := ResolveExecutorRef("dsh", func(string) (bool, string) { return true, "" }); err == nil {
		t.Fatal("非 ref 词形应拒绝")
	}
}

func TestExecutorDecl418(t *testing.T) {
	raw := []byte(`kind: Workflow
metadata: {name: wf, scope: global}
spec:
  phases:
    - name: plan-design
      unit: agent
      op: plan-design
      executor: {ref: "provider-ops/global/devops-plan"}
      outputs: [PlanDoc]
    - name: gate
      executor: inner
    - name: legacy
      executor: dsh
`)
	refs := ExecutorRefOfSpec(raw)
	if len(refs) != 1 || refs[0] != "provider-ops/global/devops-plan" {
		t.Fatalf("ref 词形应被投影: %v", refs)
	}
	// 旧标量词形兼容：Executor 面仍有词（planNodeOf 判据 Executor != "inner" 不翻转）
	nodes := DocsSpecs{Lookup: func(string) ([]byte, bool) { return raw, true }}.ResolveSpec("wf").Nodes
	if len(nodes) != 3 {
		t.Fatalf("三节点应全投影: %+v", nodes)
	}
	if nodes[0].ExecutorRef != "provider-ops/global/devops-plan" || nodes[0].Executor != "provider-ops/global/devops-plan" {
		t.Fatalf("ref 词形投影不符: %+v", nodes[0])
	}
	if nodes[1].Executor != "inner" || nodes[1].ExecutorRef != "" {
		t.Fatalf("inner 标量应透传: %+v", nodes[1])
	}
	if nodes[2].Executor != "dsh" {
		t.Fatalf("dsh 标量应透传: %+v", nodes[2])
	}
}

func TestSupplyChain418(t *testing.T) {
	spec := map[string]any{
		"supplyChain": []any{
			map[string]any{"component": "connectops-codex", "pin": "v0.1.0"},
			map[string]any{"component": "connectops-docs", "pin": ">=0.1"},
		},
	}
	items := SupplyChainOfSpec(spec)
	if err := ValidateSupplyChain(items); err != nil {
		t.Fatalf("合法词形应过: %v", err)
	}
	if len(items) != 2 || items[0].Component != "connectops-codex" {
		t.Fatalf("解析不符: %+v", items)
	}
	// 词形错误
	if err := ValidateSupplyChain([]SupplyChainItem{{Component: ""}, {Component: "x", Pin: "abc"}}); err == nil {
		t.Fatal("缺 component/坏 pin 应拒绝")
	}
	// resolver 缺席=提示不阻塞
	gaps, adv := SupplyChainGaps(items, nil)
	if len(gaps) != 0 || len(adv) != 2 {
		t.Fatalf("nil resolver 应只提示: gaps=%v adv=%v", gaps, adv)
	}
	// 在账=过
	gaps, _ = SupplyChainGaps(items, func(string, string) (bool, string) { return true, "" })
	if len(gaps) != 0 {
		t.Fatalf("在账不应有 gap: %v", gaps)
	}
	// 不在账=逐项 gap
	gaps, _ = SupplyChainGaps(items, func(component, pin string) (bool, string) { return false, "不在账" })
	if len(gaps) != 2 || !contains418(gaps[0], "connectops-codex") {
		t.Fatalf("应逐项 gap: %v", gaps)
	}
}

func TestPlanPair418(t *testing.T) {
	// 零声明放行
	if err := VerifyPlanPair(PlanPairOf(nil), nil); err != nil {
		t.Fatalf("零声明应放行: %v", err)
	}
	// 半对拒绝
	if err := VerifyPlanPair(PlanItemPair{Doc: "d"}, nil); err == nil {
		t.Fatal("只有 doc 应拒绝")
	}
	if err := VerifyPlanPair(PlanItemPair{Scheme: "s"}, nil); err == nil {
		t.Fatal("只有 scheme 应拒绝")
	}
	// 全对：结构面过，judge 拒则拒
	pair := PlanItemPair{Doc: "d", Scheme: "s"}
	if err := VerifyPlanPair(pair, nil); err != nil {
		t.Fatalf("全对结构面应过: %v", err)
	}
	if err := VerifyPlanPair(pair, func(string, string) (bool, string) { return false, "scheme 缺 doc 声明的变更点" }); err == nil {
		t.Fatal("judge 不一致应拒绝")
	}
	// PlanPairOf 解析
	got := PlanPairOf(map[string]any{"planItem": map[string]any{"doc": "d", "scheme": "s"}})
	if got.Doc != "d" || got.Scheme != "s" {
		t.Fatalf("解析不符: %+v", got)
	}
}

func contains418(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
