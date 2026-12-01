package scheme

import (
	"strings"
	"testing"
)

func loadScopes(t *testing.T, extra string) *Scheme {
	t.Helper()
	raw := "apiVersion: core/v1\nkind: Scheme\nmetadata: {name: t}\nspec:\n  version: t\n  kinds:\n    - {kind: Scheme, builtin: true, storage: \"t.yaml\", spec: {version: \"!string\"}}\n" + extra
	s, err := Load([]byte(raw))
	if err != nil {
		t.Fatalf("scheme load: %v", err)
	}
	return s
}

func TestBuiltinScopeDomainsAutoRegistered(t *testing.T) {
	s := loadScopes(t, "") // 声明缺席——builtin 五域自注册
	for _, d := range BuiltinScopeDomains() {
		got, ok := s.LookupScope(d)
		if !ok {
			t.Fatalf("内置域 %s 应自注册在册", d)
		}
		if got.Name != d {
			t.Fatalf("在册词形不符：%+v", got)
		}
	}
	if !s.ScopeRegistered("devops") || !s.ScopeRegistered("") {
		t.Fatalf("在册判定不符（空词恒放行——不裁决四层物化词）")
	}
}

func TestScopeDeclParseAndOverride(t *testing.T) {
	s := loadScopes(t, `  scopes:
    - {name: business, system: business-system}
    - {name: retail, parent: business, system: cbs-retail}
`)
	got, ok := s.LookupScope("retail")
	if !ok || got.Parent != "business" || got.System != "cbs-retail" {
		t.Fatalf("声明域解析不符：%+v ok=%v", got, ok)
	}
	// 声明覆盖内置缺省（system 宿主绑定落册——§3.1 一个 scope 一个宿主）
	b, ok := s.LookupScope("business")
	if !ok || b.System != "business-system" {
		t.Fatalf("声明覆盖内置域不符：%+v", b)
	}
}

func TestLookupCaseAndTrim(t *testing.T) {
	s := loadScopes(t, `  scopes: [{name: Business}]`)
	if !s.ScopeRegistered(" business ") {
		t.Fatal("词形归一（大小写/空白）应在册")
	}
}

func TestValidateScopeRegisteredWordforms(t *testing.T) {
	s := loadScopes(t, "")
	if err := ValidateScopeRegistered(s, "devops"); err != nil {
		t.Fatalf("在册域放行：%v", err)
	}
	if err := ValidateScopeRegistered(s, ""); err != nil {
		t.Fatalf("空词放行（不涉域）：%v", err)
	}
	err := ValidateScopeRegistered(s, "nosuch")
	if err == nil || !strings.Contains(err.Error(), "未注册") || !strings.Contains(err.Error(), "devops") {
		t.Fatalf("未注册域应拒绝并列在册域提示：%v", err)
	}
	if ValidateScopeRegistered(nil, "anything") != nil {
		t.Fatal("scheme 缺席=不裁决（装配缺席零翻转）")
	}
}

func TestScopesHotReplaceFollow(t *testing.T) {
	s := loadScopes(t, "")
	if s.ScopeRegistered("retail") {
		t.Fatal("声明前 retail 不在册")
	}
	nx := loadScopes(t, `  scopes: [{name: retail}]`)
	if !nx.ScopeRegistered("retail") {
		t.Fatal("声明后 retail 在册（热刷新跟随——Replace 同口径）")
	}
}
