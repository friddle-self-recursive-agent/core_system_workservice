// scope_registry.go —— Scope 命名空间引擎级注册表（#170 C1 最小引擎面）。
//
// 裁决（2026-11-30）：scope=namespace 可注册——business/core/devops/develop… 不是硬编码
// 词，是可注册的命名空间；一个 scope 只能绑定一个 system 宿主（business-scope.md §3.1
// scope-management-system 属性），一个 system 可绑多 scope。当前实现里 scope 是散落的
// 字符串（ServiceDesc.scope、metadata.scope 四层词、agent.eventScopes）无注册机制——
// 本面先落注册表与查询/校验判定（声明面+判定面），写路径 admission 接线（未注册 scope
// 拒绝）随 C2 kind 绑定同批接线（declared——admission 全量翻转需要现存部署 scope 词形
// 普查，独立轮落地，不静默半翻转）。
//
// 口径：本注册表管**顶层域 namespace**（与 metadata.scope 的 builtin/global/systems/<s>
// 四层物化词正交——scope-system.md §2「目录即域+scope」）；builtin 五域（core/business/
// shared/devops/develop）启动即自注册（声明缺席也在册——LookupScope 兜底投影）；system
// 安装时经 spec.scopes 声明注册其自带 scope（C3 翻译器接线后由安装清单落声明）。
package scheme

import (
	"fmt"
	"strings"
)

// ScopeDecl spec.scopes 行（#170 C1）。
type ScopeDecl struct {
	Name   string `yaml:"name" json:"name"`       // 域 namespace 名（顶层段；小写词形）
	Parent string `yaml:"parent,omitempty" json:"parent,omitempty"` // 父域（嵌套 namespace；空=顶层）
	System string `yaml:"system,omitempty" json:"system,omitempty"` // 宿主 system 引用（§3.1 scope-management-system——一个 scope 至多一个宿主）
}

// builtinScopeDomains 内置域自注册集（scope-system.md §2 域表 + #170 裁决 develop 域；
// 声明缺席也在册——域 namespace 不是「声明了才存在」的词表，是引擎既有事实的显式化）。
var builtinScopeDomains = []string{"core", "business", "shared", "devops", "develop"}

// scopesLocked 解析生效注册表（调用方持读锁）：spec.scopes 声明 ∪ builtin 五域
// （声明同名词形覆盖内置缺省——声明是显式化不是新增）。
func (s *Scheme) scopesLocked() map[string]ScopeDecl {
	out := make(map[string]ScopeDecl, len(builtinScopeDomains)+len(s.Spec.Scopes))
	for _, n := range builtinScopeDomains {
		out[n] = ScopeDecl{Name: n}
	}
	for _, d := range s.Spec.Scopes {
		if strings.TrimSpace(d.Name) == "" {
			continue
		}
		out[strings.ToLower(d.Name)] = d
	}
	return out
}

// LookupScope 域 namespace 查询（builtin 五域恒命中——自注册；声明域随 scheme 热刷新）。
func (s *Scheme) LookupScope(name string) (ScopeDecl, bool) {
	if s == nil {
		return ScopeDecl{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	d, ok := s.scopesLocked()[strings.ToLower(strings.TrimSpace(name))]
	return d, ok
}

// ScopeRegistered 域 namespace 在册判定（admission 判定单点——C2 接线前的预置判定面；
// 空串=未涉域（四层物化词/空 scope 场景）恒放行，零误拦）。
func (s *Scheme) ScopeRegistered(name string) bool {
	if strings.TrimSpace(name) == "" {
		return true // 空词=不涉域 namespace——注册表不裁决四层物化词
	}
	_, ok := s.LookupScope(name)
	return ok
}

// ValidateScopeRegistered admission 校验词形（C2 写路径接线时的判定口径；独立导出供
// repository/apiserver 双侧同源调用——未注册=聚合错误人读词形，含在册域提示）。
func ValidateScopeRegistered(s *Scheme, scope string) error {
	if s == nil || s.ScopeRegistered(scope) {
		return nil
	}
	return fmt.Errorf("scheme: scope %q 未注册（Scope 命名空间注册表——#170 C1；在册域=%v）",
		scope, BuiltinScopeDomains())
}

// BuiltinScopeDomains 内置域清单（投影只读）。
func BuiltinScopeDomains() []string {
	return append([]string{}, builtinScopeDomains...)
}
