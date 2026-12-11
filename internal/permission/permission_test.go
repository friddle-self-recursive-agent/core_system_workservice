package permission

import (
	"strings"
	"testing"
)

const roleDevtools = `apiVersion: core/v1
kind: Role
metadata: {name: devtools-admin, scope: global}
spec:
  on: [agent/ci-repair-agent]
  permissions:
  - {scope: "systems/developer-system/*", actions: [read, write, approve]}
  - {scope: "ops/onedev-ci", actions: [call]}
`

const roleReadonly = `apiVersion: core/v1
kind: Role
metadata: {name: readonly, scope: global}
spec:
  permissions:
  - {scope: "global/*", actions: [read]}
`

const groupDevtools = `apiVersion: core/v1
kind: Group
metadata: {name: devtools-team, scope: global}
spec:
  roles: [role/devtools-admin]
`

func loadFixtures(t *testing.T) *System {
	t.Helper()
	s := &System{}
	err := s.LoadObjects([]ObjectDoc{
		{Kind: "Role", Name: "devtools-admin", Scope: "global", Content: []byte(roleDevtools)},
		{Kind: "Role", Name: "readonly", Scope: "global", Content: []byte(roleReadonly)},
		{Kind: "Group", Name: "devtools-team", Scope: "global", Content: []byte(groupDevtools)},
	})
	if err != nil {
		t.Fatalf("LoadObjects: %v", err)
	}
	return s
}

func TestLoadObjectsAndCheck(t *testing.T) {
	s := loadFixtures(t)
	snap := s.Snapshot()
	// #455：快照含内置 seed 对象 global/admin（fixtures 2 个 role + 内置 1 个）。
	if snap == nil || len(snap.Roles) != 3 || len(snap.Groups) != 1 {
		t.Fatalf("装载计数不符: %v %v", snap.Roles, snap.Groups)
	}
	if snap.Roles[DefaultAdmin] == nil {
		t.Fatal("内置 admin 对象应随装载 seed 在册（快照装载面，非判定短路）")
	}
	if snap.Gen != 1 {
		t.Fatalf("首次装载代次应为 1，得 %d", snap.Gen)
	}

	// role 权限表查表：断言 role 名（带 kind 前缀惯例）命中对象授权。
	// 对象域=对象 scope 值（系统层 "<n>"），模式 systems/developer-system/* 经路径形匹配。
	sub := Subject{User: "agent:ci", Roles: []string{"role/devtools-admin"}}
	if err := s.Check(sub, "developer-system", "write", ByRole); err != nil {
		t.Fatalf("持 role 主体应放行（系统层域）: %v", err)
	}
	if err := s.Check(sub, "developer-system/inst-1", "write", ByRole); err != nil {
		t.Fatalf("实例层域应被子域通配覆盖: %v", err)
	}
	// scope 域外拒绝（骨架 1：对象落在哪个 scope 受哪层权限管）。
	if err := s.Check(sub, "global", "write", ByRole); err == nil {
		t.Fatal("scope 外应拒绝")
	}
	if err := s.Check(sub, "other-system", "write", ByRole); err == nil {
		t.Fatal("跨系统域应拒绝")
	}
	// 未知 role 名=断言不产生权限（授权只来自 Role 对象）。
	if err := s.Check(Subject{User: "x", Roles: []string{"role/nope"}}, "developer-system", "write", ByRole); err == nil {
		t.Fatal("未注册 role 应拒绝")
	}
}

func TestCheckViaGroupBinding(t *testing.T) {
	s := loadFixtures(t)
	// user→group→role 链：group 绑定带前缀引用（role/devtools-admin），装载时已规整。
	sub := Subject{User: "u-zhang", Groups: []string{"group/devtools-team"}}
	if err := s.Check(sub, "systems/developer-system/x", "write", ByRole); err != nil {
		t.Fatalf("经 group 绑定应放行: %v", err)
	}
	if err := s.Check(sub, "ops/onedev-ci", "call", ByRole); err != nil {
		t.Fatalf("group 链第二条权限应放行: %v", err)
	}
	// group 不直接绑权限：无 role 落点的 group 断言无授权。
	if err := s.Check(Subject{Groups: []string{"group/empty"}}, "global", "write", ByRole); err == nil {
		t.Fatal("无 role 绑定的 group 应拒绝")
	}
}

func TestDefaultAdminAndHardRules(t *testing.T) {
	s := loadFixtures(t)
	sub := Subject{User: "cored:local", Roles: []string{DefaultAdmin}}
	if err := s.Check(sub, "任意/未注册域", "write", ByRole); err != nil {
		t.Fatalf("内置 admin 应全权限: %v", err)
	}
	if err := HardRules("agent/builtinRoot", "delete"); err == nil {
		t.Fatal("硬规则应拒删 builtinRoot")
	}
}

func TestWildcardAction(t *testing.T) {
	s := &System{}
	if err := s.LoadObjects([]ObjectDoc{{Kind: "Role", Name: "ops", Scope: "global", Content: []byte(
		`kind: Role
metadata: {name: ops}
spec:
  permissions:
  - {scope: "global/*", actions: ["*"]}
`)}}); err != nil {
		t.Fatalf("LoadObjects: %v", err)
	}
	if err := s.Check(Subject{Roles: []string{"role/ops"}}, "global", "approve", ByRole); err != nil {
		t.Fatalf("通配 action+基域应放行: %v", err)
	}
}

func TestResourceDomainExactMatch(t *testing.T) {
	s := &System{}
	if err := s.LoadObjects([]ObjectDoc{{Kind: "Role", Name: "ci-caller", Scope: "global", Content: []byte(
		`kind: Role
metadata: {name: ci-caller}
spec:
  permissions:
  - {scope: "ops/onedev-ci", actions: [call]}
`)}}); err != nil {
		t.Fatalf("LoadObjects: %v", err)
	}
	sub := Subject{User: "agent:ci", Roles: []string{"role/ci-caller"}}
	if err := s.Check(sub, "ops/onedev-ci", "call", ByRole); err != nil {
		t.Fatalf("资源域应精确放行: %v", err)
	}
	if err := s.Check(sub, "ops/onedev-ci", "write", ByRole); err == nil {
		t.Fatal("资源域外动作应拒绝")
	}
}

func TestLoadObjectsRejectsBadDocs(t *testing.T) {
	cases := []struct {
		name string
		docs []ObjectDoc
	}{
		{"坏 yaml", []ObjectDoc{{Kind: "Role", Name: "r", Content: []byte("spec: [")}}},
		{"未知 kind", []ObjectDoc{{Kind: "Agent", Name: "a", Content: []byte("kind: Agent")}}},
		{"缺名", []ObjectDoc{{Kind: "Role", Content: []byte("kind: Role\nspec: {}\n")}}},
		{"权限缺 scope", []ObjectDoc{{Kind: "Role", Name: "r", Content: []byte(
			"kind: Role\nmetadata: {name: r}\nspec:\n  permissions:\n  - {actions: [read]}\n")}}},
		{"权限缺 actions", []ObjectDoc{{Kind: "Role", Name: "r", Content: []byte(
			"kind: Role\nmetadata: {name: r}\nspec:\n  permissions:\n  - {scope: global}\n")}}},
		{"role 重名", []ObjectDoc{
			{Kind: "Role", Name: "r", Content: []byte("kind: Role\nmetadata: {name: r}\nspec: {}\n")},
			{Kind: "Role", Name: "r2", Content: []byte("kind: Role\nmetadata: {name: r}\nspec: {}\n")},
		}},
	}
	for _, c := range cases {
		s := &System{}
		if err := s.LoadObjects(c.docs); err == nil {
			t.Fatalf("%s: 应拒绝", c.name)
		}
	}
	// 整体拒绝=不半装载：坏文档批次后表保持空（快照替换语义——失败批次不上架，旧快照/nil 原封不动）。
	s := &System{}
	bad := append([]ObjectDoc{
		{Kind: "Role", Name: "good", Scope: "global", Content: []byte(roleReadonly)},
	}, cases[0].docs...)
	if err := s.LoadObjects(bad); err == nil {
		t.Fatal("含坏对象批次应整体拒绝")
	}
	if cur := s.Snapshot(); cur != nil {
		t.Fatalf("拒绝批次不得半装载: roles=%d", len(cur.Roles))
	}
}

func TestSubjectID(t *testing.T) {
	if got := (Subject{User: "u-zhang"}).ID(); got != "u-zhang" {
		t.Fatalf("user 优先: %q", got)
	}
	if got := (Subject{Roles: []string{"role/a", "role/b"}}).ID(); got != "role/a,role/b" {
		t.Fatalf("无 user 记断言: %q", got)
	}
	if got := (Subject{}).ID(); got != "anonymous" {
		t.Fatalf("全空=anonymous: %q", got)
	}
}

func TestDeniedErrorCarriesSubjectAndJudge(t *testing.T) {
	s := loadFixtures(t)
	err := s.Check(Subject{User: "agent:x", Roles: []string{"role/readonly"}}, "global/y", "write", ByRole)
	if err == nil {
		t.Fatal("应拒绝")
	}
	msg := err.Error()
	if !strings.Contains(msg, "subject=agent:x") || !strings.Contains(msg, "judged by role") {
		t.Fatalf("拒绝错误应携带主体与判定方（规则 3 留痕）: %v", msg)
	}
}

// TestBuiltinAdminIsSnapshotObject（#455）：global/admin=装载面 seed 的内置 Role 对象——
// 快照在册可查（同装载/同查询/同硬规则/同审计投影），判定走快照命中，无字面量短路。
func TestBuiltinAdminIsSnapshotObject(t *testing.T) {
	s := loadFixtures(t)
	snap := s.Snapshot()
	admin := snap.Roles[DefaultAdmin]
	if admin == nil {
		t.Fatalf("内置 admin 对象应随装载 seed 在册（键=%s）", DefaultAdmin)
	}
	if len(admin.Permissions) != 1 || admin.Permissions[0].Scope != "*" || len(admin.Permissions[0].Actions) != 1 || admin.Permissions[0].Actions[0] != "*" {
		t.Fatalf("内置 admin 授权面应为 */*: %+v", admin.Permissions)
	}
	// 断言词形两可（role/global/admin / global/admin）同路径命中快照对象：
	// 对象域（系统/实例/保留值）、资源域串、任意未注册域全域放行——放行依据=快照条目。
	for _, domain := range []string{"developer-system", "developer-system/i1", "global", "builtin", "ops/onedev-ci", "任意未注册域"} {
		for _, ref := range []string{"role/" + DefaultAdmin, DefaultAdmin} {
			if err := s.Check(Subject{User: "u", Roles: []string{ref}}, domain, "write", ByRole); err != nil {
				t.Fatalf("快照内置对象应全域放行（domain=%s ref=%s）: %v", domain, ref, err)
			}
		}
	}
	// 判定确实走快照：断言 admin 而快照缺席（零值系统）=拒绝（TestZeroValueSystemFailClosed 已证）；
	// 这里反向证——换掉快照（装载不含 admin 显式对象面=仍 seed），旧快照换代后对象仍在册。
	if err := s.LoadObjects(nil); err != nil {
		t.Fatalf("空批装载（seed 兜底）不应失败: %v", err)
	}
	if snap2 := s.Snapshot(); snap2.Roles[DefaultAdmin] == nil || len(snap2.Roles) != 1 {
		t.Fatalf("换代后内置对象应在册且仅内置对象: %v", snap2.Roles)
	}
	if err := s.Check(Subject{User: "u", Roles: []string{DefaultAdmin}}, "global", "write", ByRole); err != nil {
		t.Fatalf("换代后快照命中应放行: %v", err)
	}
}

// TestExplicitAdminDocWinsOverSeed（#455）：文档面显式提供 admin 对象=以文档面为准（seed
// 让位，对象唯一性）——部署面 global/roles/admin.yaml 词形（metadata.name=admin）与其
// 自定义授权条目照常生效，seed 不复制出第二份 admin。
func TestExplicitAdminDocWinsOverSeed(t *testing.T) {
	s := &System{}
	err := s.LoadObjects([]ObjectDoc{{Kind: "Role", Name: "admin", Scope: "global", Content: []byte(
		`kind: Role
metadata: {name: admin, scope: global}
spec:
  on: [agent/core-headless]
  permissions:
  - {scope: global, actions: ["*"]}
  - {scope: "systems/x/*", actions: [read]}
`)}})
	if err != nil {
		t.Fatalf("显式 admin 对象装载应成功: %v", err)
	}
	snap := s.Snapshot()
	// #472：短名 admin 规整为内置键——快照键=global/admin（断言与键同词形，键劈叉即判定脱靶）。
	if len(snap.Roles) != 1 || snap.Roles[DefaultAdmin] == nil || snap.Roles["admin"] != nil {
		t.Fatalf("显式在册=无 seed 复制（唯一 admin 对象，键=规整词形）: %v", snap.Roles)
	}
	if !snap.Roles[DefaultAdmin].HoldsOn("agent/core-headless") || len(snap.Roles[DefaultAdmin].Permissions) != 2 {
		t.Fatalf("文档面授权面应原样生效: %+v", snap.Roles[DefaultAdmin])
	}
	// 文档面授权照常判定（文档面为准=权限面可运营，不回退内置全权）。
	// 断言词形两可：短名 role/admin（#472 规整）与内置词形 global/admin 同键命中。
	if err := s.Check(Subject{User: "u", Roles: []string{"role/admin"}}, "global", "write", ByRole); err != nil {
		t.Fatalf("显式 admin 命中应放行: %v", err)
	}
	if err := s.Check(Subject{User: "u", Roles: []string{DefaultAdmin}}, "global", "write", ByRole); err != nil {
		t.Fatalf("global/admin 断言应命中同一规整键: %v", err)
	}
	if err := s.Check(Subject{User: "u", Roles: []string{"role/admin"}}, "x/i", "read", ByRole); err != nil {
		t.Fatalf("显式 admin 条目应按文档面判: %v", err)
	}
	if err := s.Check(Subject{User: "u", Roles: []string{"role/admin"}}, "x/i", "write", ByRole); err == nil {
		t.Fatal("显式 admin 越条目动作应拒绝（文档面为准——不再有字面量全权直通）")
	}
}
