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

// TestScopeSystemBindingUniqueHost #172 §3.1 第四道 lint：一个 scope 至多一个宿主
// system（scope-management-system）——同名 scope 第二次绑定到不同 system=拒绝；
// 同宿主重复安装=幂等；一 system 多 scope 合法。
func TestScopeSystemBindingUniqueHost(t *testing.T) {
	s := loadScopes(t, `  scopes: [{name: retail, system: retail-management}]`)

	// 声明面已绑宿主：同宿主幂等（不新增、不报错），异宿主拒绝。
	if added, err := s.BindScopeSystem(ScopeDecl{Name: "retail", System: "retail-management"}); added || err != nil {
		t.Fatalf("同宿主重复绑定应幂等: added=%v err=%v", added, err)
	}
	if _, err := s.BindScopeSystem(ScopeDecl{Name: "retail", System: "other-system"}); err == nil ||
		!strings.Contains(err.Error(), "一个 scope 至多一个宿主") {
		t.Fatalf("声明面已绑宿主后异 system 绑定应拒绝: %v", err)
	}

	// 运行期新域名：首个 system 绑定成功；第二个 system 同 scope=拒绝且不覆盖。
	if added, err := s.BindScopeSystem(ScopeDecl{Name: "ops", System: "ops-a"}); !added || err != nil {
		t.Fatalf("首个宿主绑定应成功: added=%v err=%v", added, err)
	}
	if added, err := s.BindScopeSystem(ScopeDecl{Name: "ops", System: "ops-a"}); added || err != nil {
		t.Fatalf("同宿主重复安装应幂等: added=%v err=%v", added, err)
	}
	if _, err := s.BindScopeSystem(ScopeDecl{Name: "ops", System: "ops-b"}); err == nil ||
		!strings.Contains(err.Error(), "已绑定 system") {
		t.Fatalf("一 scope 双 system 绑定应拒绝: %v", err)
	}
	if s.RegisterScope(ScopeDecl{Name: "ops", System: "ops-b"}) {
		t.Fatal("兼容面 RegisterScope 冲突不应报新增")
	}
	if got, ok := s.LookupScope("ops"); !ok || got.System != "ops-a" {
		t.Fatalf("拒绝后既有宿主绑定被覆盖: %+v ok=%v", got, ok)
	}

	// 一 system 可绑多 scope（反向合法）。
	if added, err := s.BindScopeSystem(ScopeDecl{Name: "ops-2", System: "ops-a"}); !added || err != nil {
		t.Fatalf("一 system 多 scope 应合法: added=%v err=%v", added, err)
	}
}

// TestScopeDeclDuplicateHostRejected #172 声明面：spec.scopes 同名 scope 的第二个声明=
// Load 拒绝，不 last-wins。
func TestScopeDeclDuplicateHostRejected(t *testing.T) {
	raw := "apiVersion: core/v1\nkind: Scheme\nmetadata: {name: t}\nspec:\n  version: t\n  kinds:\n" +
		"    - {kind: Scheme, builtin: true, storage: \"t.yaml\"}\n" +
		"  scopes:\n    - {name: business, system: business-system}\n    - {name: business, system: other-system}\n"
	_, err := Load([]byte(raw))
	if err == nil || !strings.Contains(err.Error(), "重复声明") || !strings.Contains(err.Error(), "一个 scope 至多一个宿主") {
		t.Fatalf("同名 scope 双宿主声明应拒绝: %v", err)
	}
}

// TestScopeIsolation T-ENG-01（scope-system.md §5.1）：isolation 声明→Isolation 投影——
// hard 仅显式声明；soft/未声明/未注册（含子树词形回退顶层段）一律 soft（缺省软）。
func TestScopeIsolation(t *testing.T) {
	s := loadScopes(t, `  scopes:
    - {name: finance, isolation: hard}
    - {name: retail, parent: business, isolation: soft}
`)
	if got := s.Isolation("finance"); got != IsolationHard {
		t.Fatalf("finance isolation=hard 应投影 hard，实得 %q", got)
	}
	// 子树词形回退顶层段（事件 scope finance/ledger → 域 finance）。
	if got := s.Isolation("finance/ledger"); got != IsolationHard {
		t.Fatalf("子树词形应回退顶层段 hard，实得 %q", got)
	}
	if got := s.Isolation("retail"); got != IsolationSoft {
		t.Fatalf("声明 soft 应投影 soft，实得 %q", got)
	}
	if got := s.Isolation("business"); got != IsolationSoft {
		t.Fatalf("builtin 域未声明应缺省 soft，实得 %q", got)
	}
	if got := s.Isolation("nosuch/domain"); got != IsolationSoft {
		t.Fatalf("未注册 scope 应缺省 soft（不发明硬闸），实得 %q", got)
	}
}
