package permission

import (
	"strings"
	"testing"
)

// #472 生产权限拒判回归：文档面 Role 对象以短名 `admin` 在册（metadata.name=admin，
// permissions={scope: global, actions:['*']}、spec.on 挂载），主体断言却是词形
// global/admin（env-token 投影 / User 文档 roles）与 role/admin（Group 绑定）——
// 装载键与断言词形劈叉致快照 roles=1 但判定全脱靶，写面全线 denied。
func TestAdminShortNameDocAdmitsGlobalAdminAssertion(t *testing.T) {
	doc := `apiVersion: core/v1
kind: Role
metadata:
  name: admin
  scope: global
spec:
  on: [agent/core-headless]
  permissions:
    - {scope: global, actions: ['*']}
    - {scope: systems/self-recursive-core/*, actions: ['*']}
`
	s := &System{}
	docs := []ObjectDoc{{Kind: "Role", Name: "admin", Scope: "global", Content: []byte(doc)}}
	if err := s.LoadObjects(docs); err != nil {
		t.Fatalf("装载: %v", err)
	}
	snap := s.Snapshot()
	if len(snap.Roles) != 1 {
		t.Fatalf("admin 短名应规整为内置键（seed 让位，不双对象）：roles=%d", len(snap.Roles))
	}
	if _, ok := snap.Roles[builtinAdminKey]; !ok {
		t.Fatalf("快照键应为 %s，实得集合 %v", builtinAdminKey, keys(snap.Roles))
	}
	if _, ok := snap.Roles["admin"]; ok {
		t.Fatal("短名键不应另立（键劈叉=断言脱靶根因）")
	}
	// env-token 投影断言词形
	if err := s.Check(Subject{User: "user/global/env-token", Roles: []string{"global/admin"}}, "global", "write", ByRole); err != nil {
		t.Fatalf("global/admin 断言应放行 global 写: %v", err)
	}
	// User 文档 roles 词形（role/ 前缀）
	if err := s.Check(Subject{User: "user/global/friddle", Roles: []string{"role/global/admin"}}, "systems/self-recursive-core/instances/x", "write", ByRole); err != nil {
		t.Fatalf("role/global/admin 断言应放行系统实例写: %v", err)
	}
	// Group 绑定短名 role/admin（normalizeRef 规整到内置键）
	gdoc := `apiVersion: core/v1
kind: Group
metadata:
  name: core-operators
  scope: global
spec:
  roles: [role/admin]
`
	if err := s.LoadObjects(append(docs, ObjectDoc{Kind: "Group", Name: "core-operators", Scope: "global", Content: []byte(gdoc)})); err != nil {
		t.Fatalf("装载含 Group: %v", err)
	}
	if err := s.Check(Subject{User: "user/global/op", Groups: []string{"core-operators"}}, "global", "write", ByRole); err != nil {
		t.Fatalf("组绑定 role/admin 应规整命中内置键: %v", err)
	}
	// 两词形同时在册=同一对象 dedupe，不报授权歧义
	both := []ObjectDoc{
		{Kind: "Role", Name: "admin", Scope: "global", Content: []byte(doc)},
		{Kind: "Role", Name: builtinAdminKey, Scope: "global", Content: []byte(builtinAdminRoleDoc)},
	}
	s2 := &System{}
	if err := s2.LoadObjects(both); err != nil {
		t.Fatalf("admin 两词形在册应 dedupe 不报错: %v", err)
	}
	if got := len(s2.Snapshot().Roles); got != 1 {
		t.Fatalf("两词形应收敛为一对象：roles=%d", got)
	}
	// 匿名仍拒
	err := s.Check(Subject{}, "global", "write", ByRole)
	if err == nil || !strings.Contains(err.Error(), "anonymous") {
		t.Fatalf("匿名应拒: %v", err)
	}
}

func keys(m map[string]*Role) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
