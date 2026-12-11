package permission

import "testing"

// fence_test.go —— #458 围栏收敛判定单点测试（Permission.md 规则 8：agent.role ∩ workflow.scope，
// 无字面量短路——admin 亦走快照内置对象；上限只许收敛不许放大）。

func seedSnap(t *testing.T) *System {
	t.Helper()
	s := &System{}
	err := s.LoadObjects([]ObjectDoc{
		{Kind: "Role", Name: "devops-ops", Scope: "global", Content: []byte("apiVersion: core/v1\nkind: Role\nmetadata: {name: devops-ops, scope: global}\nspec:\n  permissions:\n    - {scope: \"systems/devops/*\", actions: [read, write, call]}\n")},
		{Kind: "Role", Name: "developer-ops", Scope: "global", Content: []byte("apiVersion: core/v1\nkind: Role\nmetadata: {name: developer-ops, scope: global}\nspec:\n  permissions:\n    - {scope: \"systems/developer-system/*\", actions: [read, write, call]}\n")},
		{Kind: "Role", Name: "global-admin", Scope: "global", Content: []byte("apiVersion: core/v1\nkind: Role\nmetadata: {name: global-admin, scope: global}\nspec:\n  permissions:\n    - {scope: \"global\", actions: [\"*\"]}\n")},
	})
	if err != nil {
		t.Fatalf("装载: %v", err)
	}
	return s
}

func TestCheckFencedSystemScopeAdmits(t *testing.T) {
	s := seedSnap(t)
	// devops-ops 条目落 systems/devops 域 → devops 围栏内对象写域判定沿用既有 Check。
	sub := Subject{User: "agent:a", Roles: []string{"role/devops-ops"}}
	fr := s.CheckFenced(sub, "devops", "devops/ci", "write", ByRole)
	if !fr.Admitted || fr.FencedOff != 0 {
		t.Fatalf("同域条目应放行: %+v", fr)
	}
	// 同一主体在 developer-system 围栏内：条目越 scope 不参与 → FencedOff=1 拒绝。
	fr2 := s.CheckFenced(sub, "developer-system", "developer-system/worker", "write", ByRole)
	if fr2.Admitted || fr2.FencedOff != 1 {
		t.Fatalf("越 scope 条目应不参与判定（拒绝+注记）: %+v", fr2)
	}
}

func TestCheckFencedGlobalScopeNoFence(t *testing.T) {
	s := seedSnap(t)
	// global workflow/空 scope=无围栏面：上限缺席=不收窄，既有 Check 判据零翻转。
	sub := Subject{User: "agent:b", Roles: []string{"role/developer-ops"}}
	fr := s.CheckFenced(sub, "global", "developer-system/worker", "write", ByRole)
	if !fr.Admitted || fr.FencedOff != 0 {
		t.Fatalf("global workflow=无围栏面（不收窄）: %+v", fr)
	}
	fr2 := s.CheckFenced(sub, "", "developer-system/worker", "write", ByRole)
	if !fr2.Admitted {
		t.Fatalf("空 scope=无围栏面: %+v", fr2)
	}
}

func TestCheckFencedAdminNoLiteralShortCircuit(t *testing.T) {
	s := seedSnap(t)
	// global/admin 字面量短路在围栏面不绕过（规则 8 无字面量短路）——全域条目越 system
	// 围栏上限，不参与判定=拒绝+注记可查。
	sub := Subject{User: "agent:c", Roles: []string{"role/global/admin"}}
	fr := s.CheckFenced(sub, "devops", "devops/ci", "write", ByRole)
	if fr.Admitted {
		t.Fatalf("全域 admin 不应绕过 system 围栏（只许收敛）: %+v", fr)
	}
	// 无围栏面（global workflow）：seed 的全域 `*` 条目照常命中=放行（#455 无字面量短路
	// ——放行依据是快照内置对象的 `*/*` 条目，不再需要字面量直通）。
	if fr2 := s.CheckFenced(sub, "global", "devops/ci", "write", ByRole); !fr2.Admitted {
		t.Fatalf("无围栏面 admin 应经快照 seed 对象放行: %+v", fr2)
	}
}

func TestCheckFencedInstanceDomainNeedsInstanceScopedEntry(t *testing.T) {
	s := seedSnap(t)
	// 系统层条目（systems/devops/*）不落在实例围栏（systems/devops/instances/prod）内——
	// 实例 workflow 需实例层授权条目（就近遮蔽只许收敛）。
	sub := Subject{User: "agent:d", Roles: []string{"role/devops-ops"}}
	fr := s.CheckFenced(sub, "devops/prod", "devops/prod/ci", "write", ByRole)
	if fr.Admitted || fr.FencedOff != 1 {
		t.Fatalf("系统层条目不应落进实例围栏: %+v", fr)
	}
}

func TestRoleTouchesDomainWordForms(t *testing.T) {
	s := seedSnap(t)
	cases := []struct {
		roleRef, domain string
		want            bool
	}{
		{"role/devops-ops", "systems/devops", true},      // 快照对象条目落域
		{"role/developer-ops", "systems/devops", false},  // 快照对象条目越域
		{"role/global/admin", "systems/anything", false}, // 全域条目越 system 上限
		{"role/unknown-x", "systems/unknown-x", true},    // 词形兜底（域形 role 精确）
		{"role/unknown-x", "systems/other", false},       // 词形兜底不命中
	}
	for i, c := range cases {
		if got := s.RoleTouchesDomain(c.roleRef, c.domain); got != c.want {
			t.Fatalf("case %d RoleTouchesDomain(%q,%q)=%v 期望 %v", i, c.roleRef, c.domain, got, c.want)
		}
	}
}
