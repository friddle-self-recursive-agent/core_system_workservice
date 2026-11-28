// plansession_adapter_test.go —— issue #52：Scheme adapter planSession 声明投影（词形
// {enabled, agent, outputs}）——缺席/损坏=ok=false 零翻转，不把空声明冒充点亮。
package scheme

import "testing"

func TestPlanSessionAdapter(t *testing.T) {
	s := &Scheme{Spec: SpecBody{Runtime: map[string]any{
		"workflows": map[string]any{"adapters": map[string]any{
			"planSession": map[string]any{
				"enabled": true, "agent": "agent/global/plan-agent",
				"outputs": []any{"PlanDoc", "ImplDoc"},
			},
		}},
	}}}
	v, ok := s.PlanSessionAdapter()
	if !ok || !v.Enabled || v.Agent != "agent/global/plan-agent" || len(v.Outputs) != 2 {
		t.Fatalf("planSession adapter 投影不符: %+v/%v", v, ok)
	}
	// 缺席=ok=false（零翻转）。
	if _, ok := (&Scheme{}).PlanSessionAdapter(); ok {
		t.Fatal("未声明 planSession 不应投影")
	}
	// enabled=false 不冒充点亮。
	s2 := &Scheme{Spec: SpecBody{Runtime: map[string]any{
		"workflows": map[string]any{"adapters": map[string]any{
			"planSession": map[string]any{"enabled": false},
		}},
	}}}
	if v2, ok := s2.PlanSessionAdapter(); !ok || v2.Enabled {
		t.Fatalf("enabled=false 不应点亮: %+v/%v", v2, ok)
	}
}
