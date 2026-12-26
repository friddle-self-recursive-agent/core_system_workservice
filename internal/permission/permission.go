// Package permission 权限系统（v0.9，接替已删除的 Policy，A44/A45）。
// 设计依据：core_system/concepts/permission.md。
// 骨架：权限只绑 role；user→role、user→group→role；默认 global/admin 全权限；
// agent 判定方灵活（agent/role/parent-agent）；跨系统由被请求方（B 侧）判定。
package permission

import (
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Permission 一条权限（scope 域 + 动作）。
type Permission struct {
	Scope   string   // "global"、"systems/<name>/*"（system 开头各自权限域）
	Actions []string // read/write/approve/call...
}

// Role 角色（权限只出现在这里；A49：原 Bind 的对象挂载并入为 On）。
type Role struct {
	Name        string
	On          []string // 对象挂载（原 Bind.role/on，A49）
	Permissions []Permission
}

// HoldsOn 对象是否挂载了本 role。
func (r *Role) HoldsOn(obj string) bool {
	for _, o := range r.On {
		if o == obj {
			return true
		}
	}
	return false
}

// Group 组（只绑 role，不绑权限）。
type Group struct {
	Name      string
	Roles     []string
	Directory *usersys.DirectoryGroupSnapshot
}

// Subject 判定主体（v0.9 请求级主体：HTTP 写面按请求解析携带；进程级本地信任=引擎缺省 fallback）。
// User 是主体标识（user-system 目录侧未接前由调用方断言，审计留痕用）；
// Roles/Groups 是主体断言的持有关系——权限本身只由文档面 Role/Group 对象授予（objects.go 装载）。
// Source 是主体来源形态（permission.md 规则 8：cert|session=认证层注入，local-trust=本地信任
// 模式）；只由认证层/解析面写入，客户端 header/body 无法伪造，随审计行落列。
type Subject struct {
	User   string
	Groups []string
	Roles  []string
	// Workflow 主体所在 workflow 形态（#458 围栏解析锚——请求声明只作收敛面解析用，
	// 不产生任何授权：主体恒执行链解析，声明的 roles/groups 才参与判定。空=无围栏面）。
	Workflow string
	Source   string
}

// ID 主体标识摘要（审计列 subject 用）：user 优先；无 user 记断言的 roles/groups；全空=anonymous。
func (s Subject) ID() string {
	if s.User != "" {
		return s.User
	}
	parts := append(append([]string{}, s.Roles...), s.Groups...)
	if len(parts) == 0 {
		return "anonymous"
	}
	return strings.Join(parts, ",")
}

// SourceID 审计列形态：认证层注入的主体附来源后缀（谁判的链条从主体来源开始，规则 8）——
// cert/session → "主体@cert"/"主体@session"；无后缀=local-trust（本地信任/进程级 fallback，
// 既有形态零迁移）。来源只由认证层写入，客户端 header/body 无法伪造。
func (s Subject) SourceID() string {
	id := s.ID()
	switch s.Source {
	case "cert", "session":
		return id + "@" + s.Source
	default:
		return id
	}
}

// normalizeRef 引用规整：文档面惯例带 kind 前缀（role/devtools-admin、group/devtools-team），
// 注册表键为裸名——判定前统一剥前缀（#455：内置 admin 快照键=规整后形态 global/admin，
// 断言 role/global/admin 剥前缀即命中同一键，判定同路径）。
func normalizeRef(ref string) string {
	if s, ok := strings.CutPrefix(ref, "role/"); ok {
		ref = s
	} else if s, ok := strings.CutPrefix(ref, "group/"); ok {
		return s
	}
	// #472：内置 admin 短名断言（role/admin、admin——生产 docs Group 绑定形态）与内置键
	// 同对象同形态规整（objects.go canonicalRoleKey 同源——键与断言两侧劈叉即判定脱靶）。
	if ref == "admin" {
		return builtinAdminKey
	}
	return ref
}

func lookupGlobalRef[T any](objects map[string]T, ref string) (T, bool) {
	value, found := objects[ref]
	if !found {
		if name, global := strings.CutPrefix(ref, "global/"); global {
			value, found = objects[name]
		}
	}
	return value, found
}

// JudgedBy 判定方（灵活不限死，A45）。
type JudgedBy int

const (
	ByAgent  JudgedBy = iota // agent 自治（auto 级白名单内）
	ByRole                   // role 权限表查表
	ByParent                 // 上级 agent
)

// String 判定方名（审计留痕可读：谁判的——permission.md 规则 3）。
func (j JudgedBy) String() string {
	switch j {
	case ByAgent:
		return "agent"
	case ByRole:
		return "role"
	case ByParent:
		return "parent-agent"
	}
	return fmt.Sprintf("judged-by(%d)", int(j))
}

// Snapshot 权威快照（装载即快照，objects.go）：不可变整体替换——判定高频读/装载低频写，
// 读方无锁共享（热装载原子换指针，判定永远对某一代完整快照进行，不判半装载态）。
// Gen 权威代次：成功装载一次 +1（0=从未装载）——判定依据可追（permission.md 规则 3 留痕）。
type Snapshot struct {
	Roles  map[string]*Role
	Groups map[string]*Group
	Gen    uint64
}

// System 权限系统。零值=空授权面（nil 快照）：全拒（fail-closed，宁拒不降级——#455 起
// admin 字面量短路已删除，内置 admin 走快照内置对象；启动即装载，未装载窗按零值拒）。
type System struct {
	snap atomic.Pointer[Snapshot]
}

// Snapshot 当前权威快照；未装载=nil（调用方按空授权面处理）。
func (s *System) Snapshot() *Snapshot { return s.snap.Load() }

// ResolvedRoles returns the roles a subject holds directly or through its groups.
func (s *System) ResolvedRoles(sub Subject) []*Role {
	return s.Snapshot().ResolvedRoles(sub)
}

// ResolvedRoles expands membership against this snapshot's Role and Group objects.
func (snap *Snapshot) ResolvedRoles(sub Subject) []*Role {
	if snap == nil {
		return nil
	}
	var roles []*Role
	seen := make(map[*Role]bool)
	for _, ref := range append(append([]string{}, sub.Roles...), groupsRoles(snap, sub)...) {
		if role, ok := lookupGlobalRef(snap.Roles, normalizeRef(ref)); ok && !seen[role] {
			roles = append(roles, role)
			seen[role] = true
		}
	}
	return roles
}

// NewLoadedSystem 已装载系统构造点（#455）：装载=内置 admin seed 在册（LoadObjects 同语义）
// ——测试/进程内装配用；零值 System 仍=空授权面 fail-closed（未装载窗全拒，宁拒不降级）。
func NewLoadedSystem() *System {
	s := &System{}
	if err := s.LoadObjects(nil); err != nil { // seed 兜底：空批装载=仅内置对象在册
		panic(fmt.Sprintf("permission: 内置对象装载失败: %v", err))
	}
	return s
}

// DefaultAdmin 内置全权限角色（不可删，A45；#455 起为快照内置 Role 对象键——装载面 seed，
// objects.go seedBuiltinAdminRole；判定无字面量短路，走快照命中）。
const DefaultAdmin = "global/admin"

// Check 本系统内动作判定。判定方由调用方声明（灵活）；跨系统请求走 RequestCross。
// 快照读取点：原子取当前代——热装载（LoadObjects/热刷新）只整体替换，不锁判定路径。
// global/admin（#455）：无字面量短路——内置对象每代快照 seed（objects.go），与普通 role
// 同路径查快照命中；未装载=nil 快照=零值系统 fail-closed 全拒（宁拒不降级，启动即装载）。
// "*/*" 权限域经 scopeMatch 全域命中（对象/资源/保留域原样返回，域覆盖=全域）。
func (s *System) Check(sub Subject, scope, action string, by JudgedBy) error {
	if snap := s.snap.Load(); snap != nil {
		for _, r := range sub.Roles {
			if role, ok := lookupGlobalRef(snap.Roles, normalizeRef(r)); ok && role.Holds(scope, action) {
				return nil
			}
		}
		for _, name := range groupsRoles(snap, sub) {
			if role, ok := lookupGlobalRef(snap.Roles, name); ok && role.Holds(scope, action) {
				return nil
			}
		}
	}
	return fmt.Errorf("permission: denied %s on %s (subject=%s judged by %s)", action, scope, sub.ID(), by)
}

// RequestCross 跨系统：A 的 agent 请求 B 的 agent——由 B 侧判定（A 无自判权，A45）。
// B 侧判定留痕（SessionLog/审计）。
func (s *System) RequestCross(bSubject Subject, bScope, action string, by JudgedBy) error {
	return s.Check(bSubject, bScope, action, by)
}

// FencedResult 收敛判定回执（#458 围栏设计——CheckFenced 消费面）：Admitted=判定结论；
// FencedOff=越 scope 条目数（可查注记形态，0=无收敛发生）；Domain=收敛面域（路径形）。
type FencedResult struct {
	Admitted  bool
	FencedOff int
	Domain    string
}

// CheckFenced 带 workflow 围栏的动作判定（#458 规则 24：节点 agent 有效权限 =
// `agent.role ∩ workflow.scope`）。判定序=先过 workflow scope 收敛（越 scope 条目不参与
// ——①段三元组/ops 查表与 ②段委托之前/之后各挂一次，调用方按判定链位置取用），再走
// 既有 Check 快照判定；围栏吃掉全部条目=拒绝（fail-closed，注记 FencedOff 可查不静默）。
// wfScope 空=无围栏面（手动 run/程序化通路——上限缺席=不收窄，既有 Check 行为零翻转）。
// admin 快照命中亦受围栏约束（内置对象同面同查询——无字面量短路，Permission.md 规则 8）。
func (s *System) CheckFenced(sub Subject, wfScope, scope, action string, by JudgedBy) FencedResult {
	domain := workflow.FenceDomain(wfScope)
	if domain == "global" || strings.TrimSpace(wfScope) == "" {
		// 无围栏面（global workflow/手动 run/程序化通路）：上限缺席=不收窄——既有判定。
		err := s.Check(sub, scope, action, by)
		return FencedResult{Admitted: err == nil, FencedOff: 0, Domain: domain}
	}
	kept, off := filterFencedRoles(s, sub, domain)
	if len(kept) == 0 {
		return FencedResult{Admitted: false, FencedOff: off, Domain: domain}
	}
	fenced := sub
	fenced.Roles = kept
	fenced.Groups = nil // 组→role 展开同属授权面条目：越围栏组不参与（收敛宁可窄——可查注记在 FencedOff）
	err := s.Check(fenced, scope, action, by)
	return FencedResult{Admitted: err == nil, FencedOff: off, Domain: domain}
}

// filterFencedRoles 主体断言 role 集 ∩ 收敛面域（保留命中围栏域的 role 形态条目）。
// DefaultAdmin 字面量同样受围栏（规则 8「无字面量短路」同语义——admin 走快照内置对象）。
func filterFencedRoles(s *System, sub Subject, domain string) (kept []string, off int) {
	for _, r := range sub.Roles {
		if s.roleScopeAdmits(normalizeRef(r), domain) {
			kept = append(kept, r)
			continue
		}
		off++
	}
	return kept, off
}

// scopeWithinFence 权限条目 scope 是否落在收敛面域内（#458 围栏=上限收敛面——条目自身的
// 命名空间是 workflow.scope 的子域才参与判定；"global"/"*" 是全域条目=越 system/instance
// 围栏的上限，不参与——只许收敛不许放大，Scope 就近遮蔽同源语义）。
//
// 注意方向：scopeMatch(pattern, domain)=条目覆盖请求域（判定链①段用）；这里判的是
// 条目所在域 ⊆ 围栏域（收敛过滤），两者反向——勿复用同一函数致围栏失效。
func scopeWithinFence(entryScope, fenceDomain string) bool {
	base := strings.TrimSuffix(strings.TrimSpace(entryScope), "/*")
	path := domainPath(base)
	return path == fenceDomain || strings.HasPrefix(path, fenceDomain+"/")
}

// roleScopeAdmits role 形态（或快照内同名 Role 对象的权限域集）是否落在收敛面域内：
// 任一权限条目 scope 的子域命中围栏即 admitted——条目级判定（ ∩ workflow.scope ）。
func (s *System) roleScopeAdmits(roleName, domain string) bool {
	if snap := s.snap.Load(); snap != nil {
		if role, ok := lookupGlobalRef(snap.Roles, roleName); ok {
			for _, p := range role.Permissions {
				if scopeWithinFence(p.Scope, domain) {
					return true
				}
			}
			return false // 快照命中 role 但无条目落在围栏内=不参与（admin 字面量短路同样不绕过——规则 8）
		}
	}
	// 断言形态兜底（快照未装载时按形态判——域形 role/systems/<s>/* 等）：全域 admin 形态
	// 越 system/instance 围栏（不放大）——与快照命中同口径。
	return scopeWithinFence(roleName, domain)
}

// RoleTouchesDomain role 形态触达收敛面域（#458 service 资格围栏装配面消费——快照命中
// 优先，形态兜底；与 CheckFenced 同一判定词汇表零双源）。
func (s *System) RoleTouchesDomain(roleRef, domain string) bool {
	return s.roleScopeAdmits(normalizeRef(roleRef), domain)
}

func groupsRoles(snap *Snapshot, sub Subject) []string {
	var out []string
	for _, g := range sub.Groups {
		if grp, ok := lookupGlobalRef(snap.Groups, normalizeRef(g)); ok && grp.Directory == nil {
			out = append(out, grp.Roles...)
		}
	}
	return out
}

// Holds role 是否持有某动作域的某动作。
// 动作域两种形（permission.md §1/§3 + scheme.yaml Role spec 域词汇 global|systems/<n>/*）：
//   - 对象域：apply 等对象写路径传对象 scope 值（"<n>" 系统层 / "<n>/<i>" 实例层 / global），
//     按 layout.md「路径=scope」升为路径形再匹配（"<n>"→systems/<n>）；
//   - 资源域：调用方原样传域串（如 ops/onedev-ci 的 ConnectorOps call 域），精确比对。
//
// "X/*" 模式命中基域及其子域（含基域本身）。
func (r *Role) Holds(domain, action string) bool {
	for _, p := range r.Permissions {
		if !scopeMatch(p.Scope, domain) {
			continue
		}
		for _, a := range p.Actions {
			if a == action || a == "*" {
				return true
			}
		}
	}
	return false
}

// scopeMatch 权限域模式 × 动作域：精确相等，或 "X/*" 通配（对象域经 domainPath 升路径后比对）。
// "*"（及 "*/*"）=全域条目（#455 内置 admin seed permissions=域 `*` 动作 `*`）：命中任意域
// ——对象域升路径形、资源域串、保留值原样形一律覆盖（全域条目在条目覆盖判定唯一入口收口）。
func scopeMatch(pattern, domain string) bool {
	if pattern == domain {
		return true
	}
	base, ok := strings.CutSuffix(pattern, "/*")
	if !ok {
		return pattern == "*" // 全域条目：命中任意域（#455 admin seed 形态）
	}
	if base == "*" {
		return true // "*/*"=全域通配同义
	}
	path := domainPath(domain)
	return path == base || strings.HasPrefix(path, base+"/")
}

// domainPath 动作域 → 路径形（layout.md「路径=scope」）：对象 scope 值升为目录路径；
// 已是路径形（systems/、core/ 前缀）、资源域串与保留值原样返回。
func domainPath(domain string) string {
	switch domain {
	case "", "global", "builtin":
		return domain
	}
	if strings.HasPrefix(domain, "systems/") || strings.HasPrefix(domain, "core/") || strings.HasPrefix(domain, "system_groups/") {
		return domain
	}
	if i := strings.IndexByte(domain, '/'); i >= 0 {
		// 实例层 "<system>/<instance>" → systems/<system>/instances/<instance>
		return "systems/" + domain[:i] + "/instances/" + domain[i+1:]
	}
	// 系统层 "<system>" → systems/<system>
	return "systems/" + domain
}

// HardRules 内置硬规则（原 Policy 硬规则迁入，代码级不可配置放宽，A44）。
// deny delete builtinRoot / deny disable scheme / deny remove DefaultAdmin.
// #455：生效前提=对象真实在册（快照内置 seed 保证装载面恒在册——deny 防的是真实对象，
// 不再是快照里不存在的字面量）。
func HardRules(obj, action string) error {
	if obj == "agent/builtinRoot" && (action == "delete" || action == "disable") {
		return fmt.Errorf("permission: hard rule denies %s on %s", action, obj)
	}
	if obj == "scheme/default" && action == "disable" {
		return fmt.Errorf("permission: hard rule denies %s on %s", action, obj)
	}
	if obj == DefaultAdmin && action == "delete" {
		return fmt.Errorf("permission: hard rule denies deleting %s", obj)
	}
	return nil
}

// HumanReviewKind 人审档对象类（首段，permission.md §4 机读判定 + event.md 规则 9）：
// 授权面装载类（Role|Group——LoadObjects 收编的 kind 即授权面本体）。
// 锚=规则 5/P7「改 role/绑定=改权限=高敏变更（人审）」：对授权面自身的写被拒=试图变更
// 权限结构=人审档，写路径引擎据此自产 ApprovalNeeded。hard rules 拒绝≠人审档（永不可批，
// 不产事件）；dry-run 零副作用不产事件。对象类清单可扩（User/Provider/builtin scope 随
// 声明面扩展入表），首段只收 Role|Group 与装载面同源。
func HumanReviewKind(kind string) bool {
	return kind == schemelib.KindRole || kind == schemelib.KindGroup
}
