package scheme

import (
	"strings"
	"testing"
)

func loadBindingScopes(t *testing.T) *Scheme {
	t.Helper()
	return loadScopes(t, `  scopes:
    - name: business
      system: business-system
      bindings:
        - kind: Metrics
          required: [revenue, customers]
          defaults: {currency: CNY}
    - name: retail
      parent: business
      bindings:
        - kind: Metrics
          required: [revenue, customers, storeCount]
  eventTypes:
    - {type: LoopRequested, source: core, route: dead-letter, wake: true}
    - {type: Escalate, source: core, route: dead-letter, wake: true}
    - {type: DocApplied, source: core, route: dead-letter}
`)
}

func TestBindingForInheritsParent(t *testing.T) {
	s := loadBindingScopes(t)
	b, ok := s.BindingFor("business", "Metrics")
	if !ok || len(b.Required) != 2 {
		t.Fatalf("business 绑定不符: %+v ok=%v", b, ok)
	}
	// 子域未声明该 kind 时沿 parent 继承；子域声明=覆盖（加严）
	retail, ok := s.BindingFor("retail", "Metrics")
	if !ok || len(retail.Required) != 3 {
		t.Fatalf("retail 覆盖绑定不符: %+v ok=%v", retail, ok)
	}
	if _, ok := s.BindingFor("devops", "Metrics"); ok {
		t.Fatal("未声明绑定的域不应凭空有绑定（零声明零翻转）")
	}
	if _, ok := s.BindingFor("business", "Workflow"); ok {
		t.Fatal("未声明绑定的 kind 不应命中")
	}
}

func TestValidateBindingRequiredFields(t *testing.T) {
	s := loadBindingScopes(t)
	good := map[string]any{"spec": map[string]any{"revenue": 1, "customers": 2}}
	if err := ValidateBinding(s, "business", "Metrics", good); err != nil {
		t.Fatalf("必填齐全应放行: %v", err)
	}
	bad := map[string]any{"spec": map[string]any{"revenue": 1}}
	err := ValidateBinding(s, "business", "Metrics", bad)
	if err == nil || !strings.Contains(err.Error(), "customers") || !strings.Contains(err.Error(), "Metrics@business") {
		t.Fatalf("缺字段应聚合拒绝并列缺字段: %v", err)
	}
	empty := map[string]any{"spec": map[string]any{"revenue": "  ", "customers": []any{}}}
	if err := ValidateBinding(s, "business", "Metrics", empty); err == nil {
		t.Fatal("空串/空数组应视为缺字段")
	}
	// 无绑定=放行（既有行为面）
	if err := ValidateBinding(s, "core", "Anything", map[string]any{}); err != nil {
		t.Fatalf("无绑定应放行: %v", err)
	}
}

func TestApplyBindingDefaultsOnlyMissing(t *testing.T) {
	s := loadBindingScopes(t)
	doc := map[string]any{"spec": map[string]any{"revenue": 1, "customers": 2}}
	if !ApplyBindingDefaults(s, "business", "Metrics", doc) {
		t.Fatal("缺省字段应注入")
	}
	spec := doc["spec"].(map[string]any)
	if spec["currency"] != "CNY" {
		t.Fatalf("缺省值未注入: %+v", spec)
	}
	doc2 := map[string]any{"spec": map[string]any{"currency": "USD"}}
	if ApplyBindingDefaults(s, "business", "Metrics", doc2) {
		t.Fatal("既有值不应被缺省覆盖")
	}
	if doc2["spec"].(map[string]any)["currency"] != "USD" {
		t.Fatal("既有值被覆盖")
	}
}

func TestValidateEventScopesRegistered(t *testing.T) {
	s := loadBindingScopes(t)
	if err := ValidateEventScopes(s, []string{"business/*", "devops/**", "core", "*", "**"}); err != nil {
		t.Fatalf("在册域 pattern 应放行: %v", err)
	}
	err := ValidateEventScopes(s, []string{"business/*", "nosuch/*"})
	if err == nil || !strings.Contains(err.Error(), "nosuch/*") {
		t.Fatalf("未注册域应拒绝: %v", err)
	}
}

func TestRegisterScopeDynamicAndDeclaredPriority(t *testing.T) {
	s := loadScopes(t, `  scopes: [{name: business, system: declared}]`)
	if !s.RegisterScope(ScopeDecl{Name: "developer-system", System: "developer-system"}) {
		t.Fatal("新域应注册成功")
	}
	if got, ok := s.LookupScope("developer-system"); !ok || got.System != "developer-system" {
		t.Fatalf("动态注册未在册: %+v ok=%v", got, ok)
	}
	// 声明面同名词形优先（动态注册不覆盖权威声明）
	if s.RegisterScope(ScopeDecl{Name: "business", System: "dynamic"}) {
		t.Fatal("已注册域不应重复注册")
	}
	if got, _ := s.LookupScope("business"); got.System != "declared" {
		t.Fatalf("动态注册覆盖了声明面: %+v", got)
	}
}

func TestEventTypeWakeDeclared(t *testing.T) {
	s := loadBindingScopes(t)
	et, err := s.LookupEventType("LoopRequested")
	if err != nil || !et.Wake {
		t.Fatalf("LoopRequested 应声明 wake=true: %+v err=%v", et, err)
	}
	et, _ = s.LookupEventType("DocApplied")
	if et.Wake {
		t.Fatal("DocApplied 不应声明 wake")
	}
}

func TestBindingAppliesToFourLayerSubScope(t *testing.T) {
	s := loadBindingScopes(t)
	doc := map[string]any{"spec": map[string]any{"revenue": 1, "customers": 2}}
	if err := ValidateBinding(s, "business/retail-store", "Metrics", doc); err != nil {
		t.Fatalf("顶层域绑定应作用于 business/<system> 子 scope: %v", err)
	}
	if err := ValidateBinding(s, "business/retail-store", "Metrics", map[string]any{"spec": map[string]any{"revenue": 1}}); err == nil {
		t.Fatal("子 scope 缺字段仍应拒绝")
	}
}

func TestEventScopesAllowFourLayerRoots(t *testing.T) {
	s := loadBindingScopes(t)
	if err := ValidateEventScopes(s, []string{"global/*", "builtin", "systems/*", "business/*"}); err != nil {
		t.Fatalf("四层物化词不应被域注册表误拦: %v", err)
	}
}
