// scope_registry.go —— Scope 命名空间引擎级注册表（#170 C1 注册表 + C2 KindView 绑定面）。
//
// 裁决（2026-11-30）：scope=namespace 可注册——business/core/devops/develop… 不是硬编码
// 词，是可注册的命名空间；一个 scope 只能绑定一个 system 宿主（business-scope.md §3.1
// scope-management-system 属性），一个 system 可绑多 scope。当前实现里 scope 是散落的
// 字符串（ServiceDesc.scope、metadata.scope 四层词、agent.eventScopes）无注册机制——
// 本面先落注册表与查询/校验判定（声明面+判定面），写路径 admission 由 apply 引擎的
// SpecSemantics 接线（未注册 scopeRef/eventScopes 拒绝；metadata.scope 四层物化词由目录
// 即 scope 的既有闸门裁决，不混判——见 scope-system.md §8）。
//
// 口径：本注册表管**顶层域 namespace**（与 metadata.scope 的 builtin/global/systems/<s>
// 四层物化词正交——scope-system.md §2「目录即域+scope」）；builtin 五域（core/business/
// shared/devops/develop）启动即自注册（声明缺席也在册——LookupScope 兜底投影）；system
// 安装时经 spec.scopes 声明注册其自带 scope（C3 翻译器接线后由安装清单落声明）。
package scheme

import (
	"fmt"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// ScopeBinding spec.scopes[].bindings[] 行（#170 C2 KindView）：kind 全局唯一（Metrics/
// ServiceDesc/Workflow…），**按 scope 绑定字段视图/必填闭集**——不是 kind 繁殖。required=
// spec 字段路径（点号分层；顶层字段即商业字段名），缺席=admission 拒绝；defaults=缺省值
// 注入（顶层/点号路径；只在声明面显式给出时注入，零声明=零字节翻转）。
type ScopeBinding = schemelib.ScopeSpecBindingsItem

// ScopeDecl spec.scopes 行（#170 C1）——也是 Scope 对象的 spec 形状（C1/C2 同源）。
type ScopeDecl = schemelib.ScopeSpec

// 隔离级词汇（ScopeDecl.Isolation / Scheme.Isolation 投影词——scope-system.md §5.1 两级隔离）。
const (
	// IsolationSoft 软隔离：eventScopes 只作订阅路由+缺省视图过滤，跨 scope 内部消费允许、
	// 缺声明不打断告警/审批链（AgentScopeGate 对 soft scope 事件不硬拦——T-ENG-01）。
	IsolationSoft = "soft"
	// IsolationHard 硬隔离：AgentScopeGate 派发+消费双闸门（flowbind/scope.go），越界可见
	// 告警不静默——only hard enforces the BUG-010 block logic。
	IsolationHard = "hard"
)

// Isolation scope 隔离级投影（scope-system.md §5.1 两级隔离——T-ENG-01 引擎消费面）：
//   - 在册且声明 isolation=hard → "hard"（唯一走 AgentScopeGate 既有拦阻逻辑的级别）；
//   - 其余（声明 soft/未声明/未注册/解析面缺席）→ "soft"（缺省=软：默认看多少≠能看到多少；
//     未注册默认 builtin/soft——声明缺席不发明硬闸）。
func (s *Scheme) Isolation(name string) string {
	d, ok := s.LookupScope(name)
	if !ok {
		// 事件 scope 可携子树形态（finance/ledger）——回退顶层段解析（域 namespace 词）。
		if i := strings.Index(name, "/"); i > 0 {
			d, ok = s.LookupScope(name[:i])
		}
	}
	if !ok {
		return IsolationSoft
	}
	if d.Isolation == IsolationHard {
		return IsolationHard
	}
	return IsolationSoft
}

// builtinScopeDomains 内置域自注册集（scope-system.md §2 域表 + #170 裁决 develop 域；
// 声明缺席也在册——域 namespace 不是「声明了才存在」的词表，是引擎既有事实的显式化）。
var builtinScopeDomains = []string{"core", "business", "shared", "devops", "develop"}

// scopesLocked 解析生效注册表（调用方持读锁）：spec.scopes 声明 ∪ builtin 五域 ∪ 动态注册
// （C3 安装翻译器把 system.yaml 的 domains 注册进来）——声明同名形态覆盖内置缺省。
func (s *Scheme) scopesLocked() map[string]ScopeDecl {
	out := make(map[string]ScopeDecl, len(builtinScopeDomains)+len(s.Spec.Scopes)+len(s.dynamicScopes))
	for _, n := range builtinScopeDomains {
		out[n] = ScopeDecl{Name: n}
	}
	for _, d := range s.Spec.Scopes {
		if strings.TrimSpace(d.Name) == "" {
			continue
		}
		d.Name = normalizeScopeName(d.Name)
		out[d.Name] = d
	}
	for n, d := range s.dynamicScopes {
		if _, declared := out[n]; declared {
			continue // 声明面优先于运行期注册（声明是权威）
		}
		out[n] = d
	}
	return out
}

func normalizeScopeName(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "dev" {
		return "develop" // developer-system 声明词汇 dev 是 develop 域别名（#139，scope-system.md §2 第五域）
	}
	return n
}

// LookupScope 域 namespace 查询（builtin 五域恒命中——自注册；声明域随 scheme 热刷新）。
func (s *Scheme) LookupScope(name string) (ScopeDecl, bool) {
	if s == nil {
		return ScopeDecl{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	d, ok := s.scopesLocked()[normalizeScopeName(name)]
	return d, ok
}

// BindScopeSystem §3.1 scope↔system 绑定（scope-management-system）——第四道 lint：
// 一个 scope 至多绑定一个宿主 system（一 system 可绑多 scope）。已绑不同 system=拒绝
// （返回人读错误，安装翻译器落 skipped）；同宿主重复绑定=幂等 no-op；未绑=落运行时
// 注册表。声明面 spec.scopes / builtin 域已有该 scope 时以声明为权威，运行期不补绑。
// 返回是否新增绑定（冲突/幂等=false）。
func (s *Scheme) BindScopeSystem(d ScopeDecl) (bool, error) {
	if s == nil {
		return false, nil
	}
	name := normalizeScopeName(d.Name)
	if name == "" {
		return false, fmt.Errorf("scheme: scope 宿主绑定缺 name（scope-management-system）")
	}
	host := strings.TrimSpace(d.System)
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.scopesLocked()[name]; ok {
		if bound := strings.TrimSpace(cur.System); bound != "" {
			if host != "" && bound != host {
				return false, fmt.Errorf("scheme: scope %q 已绑定 system %q，拒绝再绑 %q——一个 scope 至多一个宿主 system（scope-management-system，scope-system.md §3.1）",
					name, bound, host)
			}
			return false, nil
		}
		if s.declaredScopeLocked(name) || isBuiltinScopeDomain(name) {
			return false, nil // 声明面/builtin 域权威：宿主由 core/scheme.yaml 裁决
		}
	}
	if s.dynamicScopes != nil {
		if cur, ok := s.dynamicScopes[name]; ok {
			if strings.TrimSpace(cur.System) == "" && host != "" {
				cur.System = host
				s.dynamicScopes[name] = cur
				return true, nil
			}
			return false, nil
		}
	}
	if s.dynamicScopes == nil {
		s.dynamicScopes = map[string]ScopeDecl{}
	}
	d.Name = name
	d.System = host
	s.dynamicScopes[name] = d
	return true, nil
}

// RegisterScope 运行期注册 scope（C3 安装翻译器入口）：system.yaml 的 domains/自带 scope
// 落运行时注册表。声明面同名形态不被覆盖（声明权威）；空名/已注册/宿主冲突=no-op。
// 返回是否新增；需要区分「一 scope 一宿主」拒绝原因时用 BindScopeSystem。
func (s *Scheme) RegisterScope(d ScopeDecl) bool {
	added, err := s.BindScopeSystem(d)
	return added && err == nil
}

// declaredScopeLocked 调用方持锁：spec.scopes 声明面是否已声明该 scope。
func (s *Scheme) declaredScopeLocked(name string) bool {
	for _, d := range s.Spec.Scopes {
		if normalizeScopeName(d.Name) == name {
			return true
		}
	}
	return false
}

// isBuiltinScopeDomain 内置域自注册集判定。
func isBuiltinScopeDomain(name string) bool {
	for _, d := range builtinScopeDomains {
		if d == name {
			return true
		}
	}
	return false
}

// ScopeRegistered 域 namespace 在册判定（admission 判定单点；空串=未涉域恒放行）。
func (s *Scheme) ScopeRegistered(name string) bool {
	if strings.TrimSpace(name) == "" {
		return true // 空词=不涉域 namespace——注册表不裁决四层物化词
	}
	_, ok := s.LookupScope(name)
	return ok
}

// ValidateScopeRegistered admission 校验形态（未注册=聚合错误人读形态，含在册域提示）。
func ValidateScopeRegistered(s *Scheme, scope string) error {
	if s == nil || s.ScopeRegistered(scope) {
		return nil
	}
	return fmt.Errorf("scheme: scope %q 未注册（Scope 命名空间注册表——#170 C1；在册域=%v）",
		scope, BuiltinScopeDomains())
}

// BindingFor 按 (scope,kind) 查字段视图绑定（C2）：子域未声明时沿 parent 逐级向上找
// （子域收敛/加严；至多 8 层防环）。未声明=零绑定（既有行为面零翻转）。
func (s *Scheme) BindingFor(scope, kind string) (ScopeBinding, bool) {
	if s == nil {
		return ScopeBinding{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	scopes := s.scopesLocked()
	seen := map[string]bool{}
	name := normalizeScopeName(scope)
	// 四层物化 scope（如 business/<system>）先按整词找，再回退顶层域（域绑定对子 scope 生效）。
	names := []string{name}
	if i := strings.IndexByte(name, '/'); i > 0 {
		names = append(names, name[:i])
	}
	for _, start := range names {
		cur := start
		for depth := 0; cur != "" && depth < 8; depth++ {
			if seen[cur] {
				break
			}
			seen[cur] = true
			d, ok := scopes[cur]
			if !ok {
				break
			}
			for _, b := range d.Bindings {
				if b.Kind == kind {
					if b.Required == nil {
						b.Required = []string{}
					}
					return b, true
				}
			}
			cur = normalizeScopeName(d.Parent)
		}
	}
	return ScopeBinding{}, false
}

// ValidateBinding admission 判定：按 (scope,kind) 绑定 required[] 检查 spec 字段（点号路径；
// 缺席/null/空串/空数组=缺字段），返回聚合错误（人读列出全部缺字段）。无绑定=放行。
func ValidateBinding(s *Scheme, scope, kind string, doc map[string]any) error {
	b, ok := s.BindingFor(scope, kind)
	if !ok || len(b.Required) == 0 {
		return nil
	}
	spec, _ := doc[schemelib.EnvelopeFieldSpec].(map[string]any)
	var missing []string
	for _, field := range b.Required {
		if !fieldPresent(spec, field) {
			missing = append(missing, field)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	sort.Strings(missing)
	return fmt.Errorf("scheme: %s@%s 绑定必填字段缺席 %v（ScopeBinding required——#170 C2，%s 字段视图闭集）",
		kind, normalizeScopeName(scope), missing, normalizeScopeName(scope))
}

// fieldPresent 点号路径字段存在且非空（map[string]any / []any 空值=缺席）。
func fieldPresent(spec map[string]any, path string) bool {
	if spec == nil {
		return false
	}
	cur := any(spec)
	for _, seg := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return false
		}
		cur, ok = m[seg]
		if !ok {
			return false
		}
	}
	switch v := cur.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(v) != ""
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	}
	return true
}

// ApplyBindingDefaults 按 (scope,kind) 绑定注入缺省值（点号路径；只在声明面给出 defaults
// 时调用——零声明不重排字节/不掉注释）。返回是否改动。
func ApplyBindingDefaults(s *Scheme, scope, kind string, doc map[string]any) bool {
	b, ok := s.BindingFor(scope, kind)
	if !ok || len(b.Defaults) == 0 {
		return false
	}
	spec, _ := doc[schemelib.EnvelopeFieldSpec].(map[string]any)
	if spec == nil {
		spec = map[string]any{}
		doc[schemelib.EnvelopeFieldSpec] = spec
	}
	changed := false
	for path, val := range b.Defaults {
		if setDefaultPath(spec, path, val) {
			changed = true
		}
	}
	return changed
}

func setDefaultPath(spec map[string]any, path string, val any) bool {
	segs := strings.Split(path, ".")
	cur := spec
	for i, seg := range segs {
		if i == len(segs)-1 {
			if _, exists := cur[seg]; exists {
				return false
			}
			cur[seg] = val
			return true
		}
		next, ok := cur[seg].(map[string]any)
		if !ok {
			if _, exists := cur[seg]; exists {
				return false // 非映射现值不覆盖（声明缺省不破坏既有字节语义）
			}
			next = map[string]any{}
			cur[seg] = next
		}
		cur = next
	}
	return false
}

// ValidateEventScopes agent.spec.eventScopes 形态闸（C1）：每条 pattern 的首段是域
// namespace（`business/*`/`devops/**`/`core`），未注册=拒绝；`*`/空段=全局通配放行。
func ValidateEventScopes(s *Scheme, patterns []string) error {
	var bad []string
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" || p == "*" || p == "**" {
			continue
		}
		first := p
		if i := strings.IndexByte(p, '/'); i >= 0 {
			first = p[:i]
		}
		first = strings.TrimSuffix(first, "*")
		if first == "" || first == "*" {
			continue
		}
		// 四层物化词（global/builtin/systems）不是顶层域 namespace——agent 订阅全域事件合法。
		switch first {
		case "global", "builtin", "systems":
			continue
		}
		if !s.ScopeRegistered(first) {
			bad = append(bad, p)
		}
	}
	if len(bad) > 0 {
		sort.Strings(bad)
		return fmt.Errorf("scheme: agent.eventScopes 含未注册域 %v（Scope 注册表——#170 C1；在册域=%v）",
			bad, BuiltinScopeDomains())
	}
	return nil
}

// BuiltinScopeDomains 内置域清单（投影只读）。
func BuiltinScopeDomains() []string {
	return append([]string{}, builtinScopeDomains...)
}

// RegisterStorageSystem retains authorization for documents addressed by
// system name. It grants no ownership of domains listed by the service.
func (s *Scheme) RegisterStorageSystem(name string) {
	if name == "" || name == "builtin" || name == "global" || strings.Contains(name, "/") {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.storageSystems == nil {
		s.storageSystems = make(map[string]struct{})
	}
	s.storageSystems[name] = struct{}{}
}

// RenameRuntimeSystem publishes a committed system identity migration to the
// in-memory scope registry. The object store transaction remains the authority;
// this method is called only after that transaction succeeds.
func (s *Scheme) RenameRuntimeSystem(old, next string) {
	if s == nil || old == "" || next == "" || old == next {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.storageSystems == nil {
		s.storageSystems = map[string]struct{}{}
	}
	delete(s.storageSystems, old)
	s.storageSystems[next] = struct{}{}
	if d, ok := s.dynamicScopes[old]; ok {
		delete(s.dynamicScopes, old)
		d.Name = next
		s.dynamicScopes[next] = d
	}
	for name, d := range s.dynamicScopes {
		if d.System == old || d.System == "System/"+old {
			d.System = next
		}
		if d.Parent == old {
			d.Parent = next
		}
		s.dynamicScopes[name] = d
	}
	s.generation.Add(1)
}

// RenameDeclarationBlockers identifies root Scheme declarations that cannot be
// changed atomically with system objects. An operator must update the Scheme
// authority first; runtime bindings alone must never hide a stale declaration.
func (s *Scheme) RenameDeclarationBlockers(old, next string) []string {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var blockers []string
	for _, d := range s.Spec.Scopes {
		if normalizeScopeName(d.Name) == old || normalizeScopeName(d.Parent) == old || d.System == old || d.System == "System/"+old {
			blockers = append(blockers, "根 Scheme 仍声明旧系统作用域 "+d.Name)
		}
		if normalizeScopeName(d.Name) == next {
			blockers = append(blockers, "新系统名与根 Scheme 作用域冲突 "+d.Name)
		}
	}
	return blockers
}

// ScopeSystem returns the registered owner of a scope or its instance namespace.
func (s *Scheme) ScopeSystem(scope string) (string, bool) {
	decl, ok := s.LookupScope(scope)
	if !ok {
		parent, _, nested := strings.Cut(scope, "/")
		if nested {
			decl, ok = s.LookupScope(parent)
		}
	}
	if !ok && s != nil {
		parent, _, _ := strings.Cut(scope, "/")
		s.mu.RLock()
		_, exists := s.storageSystems[parent]
		s.mu.RUnlock()
		if exists {
			return parent, true
		}
	}
	system := decl.System
	if strings.HasPrefix(system, "System/") {
		_, system, _ = strings.Cut(system, "System/")
		system = system[strings.LastIndexByte(system, '/')+1:]
	}
	return system, ok && system != ""
}

// WorkbenchScopes projects navigation separately from runtime namespaces.
// Keeping the full registry is essential for historical keys and hard isolation.
func (s *Scheme) WorkbenchScopes() []ScopeDecl {
	var out []ScopeDecl
	if s != nil {
		s.mu.RLock()
		defer s.mu.RUnlock()
	}
	for _, name := range []string{"devops", "dev", "user", "core"} {
		d := ScopeDecl{Name: name}
		if s != nil {
			for _, x := range s.Spec.Scopes {
				if normalizeScopeName(x.Name) == normalizeScopeName(name) {
					d = x
					d.Name = name
					break
				}
			}
		}
		out = append(out, d)
	}
	if s != nil {
		for _, x := range s.Spec.Scopes {
			if !x.Workbench {
				continue
			}
			found := false
			for _, d := range out {
				if normalizeScopeName(x.Name) == normalizeScopeName(d.Name) {
					found = true
					break
				}
			}
			if !found {
				out = append(out, x)
			}
		}
	}
	return out
}
