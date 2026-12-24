// objects.go Role/Group 对象准入装载（concepts/permission.md §3：权限只绑 role，
// group 只绑 role；对象住 global/roles/<name>.yaml、global/groups/<name>.yaml——core/scheme.yaml Role/Group 行）。
// 装载即权威快照：文档面 Role/Group 对象是授权面的唯一来源——主体断言的 role 名必须能对上
// 这里装载的对象才产生权限（断言本身不授权）。装载时机：启动（失败=拒绝启动，宁拒不降级）
// + 事件驱动热装载（refresh.go：变更信号→重投影→整体替换，失败=保旧快照）。
// #455：内置 global/admin Role 对象在装载面 seed（每代快照自动包含，文档面显式提供=以文档面
// 为准去重）——判定面无字面量短路（permission.go Check 同快照路径，core_design permission.md 规则 8 权威形态）。
package permission

import (
	"fmt"
	"reflect"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// ObjectDoc 文档面对象投影（storage 无关：permission 包不反向依赖存储层，调用方从任意读源投影）。
type ObjectDoc struct {
	Kind    string // Role | Group（其余 kind 拒绝——授权面宁拒不降级）
	Name    string // 对象名（文档 metadata.name 缺席时的回退键）
	Scope   string
	Content []byte // 文档原文（yaml）
}

// objectDoc yaml 解析目标（对齐 core/scheme.yaml Role/Group spec 声明）。
type objectDoc struct {
	Metadata struct {
		Name  string `yaml:"name"`
		Scope string `yaml:"scope"`
	} `yaml:"metadata"`
	Spec struct {
		schemelib.RoleSpec `yaml:",inline"`
		Roles              []string                        `yaml:"roles"` // Group 只绑 role
		Directory          *usersys.DirectoryGroupSnapshot `yaml:"directory"`
	} `yaml:"spec"`
}

// builtinAdminKey 内置 admin 对象在快照注册表中的键（#455）：与主体断言形态同形态——
// normalizeRef（剥 role/ 前缀）后的命中键，Check 快照判定直接命中，零旁路键形。
const builtinAdminKey = DefaultAdmin

// seedBuiltinAdminRole 内置 admin Role 对象文档（#455，core_design concepts/permission.md
// 规则 8「global/admin=默认创建的内置 Role 对象」权威形态）：每代快照装载时自动 seed——
// permissions=`*/*`，metadata 注记 core/origin: builtin（对象面可查）。文档面若显式提供了
// 对象，以文档面为准（dedup 不复制——对象唯一性不变）；缺席=seed 兜底。
func seedBuiltinAdminRole(hasExplicit bool) []ObjectDoc {
	if hasExplicit {
		return nil
	}
	return []ObjectDoc{{Kind: schemelib.KindRole, Name: builtinAdminKey, Scope: "global", Content: []byte(builtinAdminRoleDoc)}}
}

const builtinAdminRoleDoc = `apiVersion: core/v1
kind: Role
metadata:
  name: global/admin
  scope: global
  annotations:
    core/origin: builtin
spec:
  permissions:
    - {scope: "*", actions: ["*"]}
`

// canonicalRoleKey 文档面 Role 名 → 快照注册表键（#472）：文档面对象惯例可写短名
// `admin`（生产 docs DB 即此形态，metadata.name=admin、group 绑定 role/admin）——它与内置
// 键 global/admin 是同一对象（scheme builtinSet [global/admin]），统一规整为内置键，
// 主体断言 global/admin（或 role/global/admin）才查得到。否则显式 `admin` 文档会让 seed
// 让位（hasExplicitAdmin）而键劈叉成两形——快照 roles=1 但断言全脱靶，写面全线拒判。
// 两形态同时在册=同一对象写了两次：dedupe 不报错，以 global/admin 形态为准（后到让位）。
func canonicalRoleKey(name string) string {
	if name == "admin" {
		return builtinAdminKey
	}
	return name
}

// LoadObjects 全量装载 Role/Group 对象（替换语义=装载即快照）。任何坏对象整体拒绝（不半装载）：
// 授权面出现解析歧义比静默缺权限更安全（permission.md 风险表：判定灵活→以确定性换可审计）。
// 重名对象拒绝（同一 role 两份=授权歧义）。
// 内置 seed（#455）：global/admin 内置 Role 对象每代快照自动包含（快照装载面 seed，不是
// 判定函数字面量短路——同装载、同查询、同硬规则保护、同审计投影）；文档面显式提供的
// `admin` 对象以文档面为准去重（对象唯一性不变，键形 dedup 注记见 builtinAdminKey）。
func (s *System) LoadObjects(docs []ObjectDoc) error {
	return s.loadObjects(docs, false)
}

func (s *System) loadObjects(docs []ObjectDoc, onlyChanges bool) error {
	roles := map[string]*Role{}
	groups := map[string]*Group{}
	hasExplicitAdmin := false
	for _, d := range docs {
		switch d.Kind {
		case schemelib.KindRole, schemelib.KindGroup:
		default:
			return fmt.Errorf("permission: 不支持的权限对象 kind %q（Role|Group）", d.Kind)
		}
		var doc objectDoc
		if err := yaml.Unmarshal(d.Content, &doc); err != nil {
			return fmt.Errorf("permission: 解析 %s %s: %w", d.Kind, d.Name, err)
		}
		name := doc.Metadata.Name
		if name == "" {
			name = d.Name
		}
		if name == "" {
			return fmt.Errorf("permission: %s 对象缺 metadata.name", d.Kind)
		}
		switch d.Kind {
		case schemelib.KindRole:
			name = canonicalRoleKey(name)
			if _, dup := roles[name]; dup {
				if name == builtinAdminKey {
					// #472：admin 两形态（admin/global/admin）同时在册=同一内置对象重复投影
					// ——dedupe 不作授权歧义报错，先到者留任（seed 让位语义同源）。
					continue
				}
				return fmt.Errorf("permission: role %q 重复装载（授权歧义拒绝）", name)
			}
			for i, p := range doc.Spec.Permissions {
				if p.Scope == "" {
					return fmt.Errorf("permission: role %q 第 %d 条权限缺 scope（权限域按 scope，骨架 1）", name, i+1)
				}
				if len(p.Actions) == 0 {
					return fmt.Errorf("permission: role %q 第 %d 条权限缺 actions", name, i+1)
				}
			}
			if name == "admin" || name == builtinAdminKey {
				hasExplicitAdmin = true // #455：文档面在册=以文档面为准（seed 让位，对象唯一性）
			}
			roles[name] = &Role{Name: name, On: doc.Spec.On, Permissions: permissionsOf(doc.Spec.RoleSpec)}
		case schemelib.KindGroup:
			if _, dup := groups[name]; dup {
				return fmt.Errorf("permission: group %q 重复装载", name)
			}
			bound := make([]string, 0, len(doc.Spec.Roles))
			for _, r := range doc.Spec.Roles {
				n := normalizeRef(r)
				if n == "" {
					return fmt.Errorf("permission: group %q 含空 role 绑定", name)
				}
				bound = append(bound, n)
			}
			groups[name] = &Group{Name: name, Roles: bound, Directory: doc.Spec.Directory}
		}
	}
	// 内置 seed（#455）：显式缺席时补 seed（dedup 时 seed 函数返回空批）。空文档批次≠零装载
	// ——seed 保证每代快照包含内置 admin 对象（装载=快照结构保证，不是判定短路）。
	for _, d := range seedBuiltinAdminRole(hasExplicitAdmin) {
		var doc objectDoc
		if err := yaml.Unmarshal(d.Content, &doc); err != nil {
			return fmt.Errorf("permission: 解析内置 %s %s: %w", d.Kind, d.Name, err)
		}
		roles[d.Name] = &Role{Name: d.Name, On: doc.Spec.On, Permissions: permissionsOf(doc.Spec.RoleSpec)}
	}
	// 替换语义收口：全批校验通过后整体上架（原子指针替换）——读者永远看到某一代完整快照；
	// 任一环节失败不触达此行 = 旧快照原封不动（热装载保旧语义的机制保证，refresh.go）。
	gen := uint64(1)
	if cur := s.snap.Load(); cur != nil {
		// Watch covers the entire object repository. Compare the validated
		// grants (including directory membership), independent of file order.
		if onlyChanges && reflect.DeepEqual(cur.Roles, roles) && reflect.DeepEqual(cur.Groups, groups) {
			return nil
		}
		gen = cur.Gen + 1 // 权威代次：成功装载一次 +1（判定留痕可追，permission.md 规则 3）
	}
	s.snap.Store(&Snapshot{Roles: roles, Groups: groups, Gen: gen})
	return nil
}

// Keep the permission API's original JSON names independent of the YAML schema.
func permissionsOf(role schemelib.RoleSpec) []Permission {
	var out []Permission
	for _, grant := range role.Permissions {
		var actions []string
		for _, action := range grant.Actions {
			actions = append(actions, string(action))
		}
		out = append(out, Permission{Scope: grant.Scope, Actions: actions})
	}
	return out
}
