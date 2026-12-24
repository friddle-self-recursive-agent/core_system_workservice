// credential.go —— 写路径凭据来源闸门（用户 2026-11-23 指示：凭据脱敏放在 Provider 里面，
// 默认走 Secret，运行时态不导出）。机械落点：Provider 对象 auth.secret.source 只允许引用式
// 取值（provider.md 规则 2——secret:/env:/vault:/keychain: 前缀），出现非引用形态=拒绝入库。
// 两个后端（git/sqlite）同一闸门——脱敏语义属存储写路径，不属后端实现细节。
//
// 边界：本闸门只挡「声明面凭据脱敏」的形态（明文直写 auth.secret.source）；真实凭据值永远
// 不进文档面——它们住部署侧 secretstore（独立 sqlite，--secrets-db），任何查询/导出面不携带。

package repository

import (
	"errors"
	"fmt"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// ErrCredentialSource Provider 凭据来源不合引用式形态（provider.md 规则 2 脱敏闸门）。
var ErrCredentialSource = errors.New("repository: 凭据来源须为引用式取值（secret:/env:/vault:/keychain:）")

// credentialSourcePrefixes 引用式取值合法前缀（provider.md 规则 2；secret:=部署侧 secretstore
// 运行时面首段，与 vault:/env:/keychain: 并列）。
var credentialSourcePrefixes = []string{"secret:", "env:", "vault:", "keychain:"}

// checkCredentialSource kind=Provider 的写路径闸门：spec.auth.secret.source 若声明则必须为
// 引用式前缀（非引用形态=明文凭据嫌疑，拒绝入库——宁可拒也不静默入库）。
// #169 随行扩展：User.spec.auth.tokenRefs[] 逐条同一前缀闸（登录凭据引用式零明文——
// builtin-user-system 登录协议的声明面形态闸；值合法性归 secretstore.Resolve 运行时面）。
// 其余 kind 零额外校验（闸门只挂在凭据声明所在对象——脱敏放在 Provider/User 里面）。
func checkCredentialSource(kind string, doc *yaml.Node) error {
	switch kind {
	case schemelib.KindProvider:
		if err := providerCredentialSource(doc); err != nil {
			return err
		}
	case schemelib.KindUser:
		if err := userTokenRefsSource(doc); err != nil {
			return err
		}
	}
	return nil
}

// providerCredentialSource Provider.auth.secret.source 引用式前缀闸（既有口径，未改动）。
func providerCredentialSource(doc *yaml.Node) error {
	spec := mapValue(doc, "spec")
	if spec == nil {
		return nil // 结构校验归 scheme/apply 管线；此处只做凭据来源形态闸门
	}
	auth := mapValue(spec, schemelib.ProviderFieldAuth)
	if auth == nil {
		return nil
	}
	secret := mapValue(auth, "secret")
	if secret == nil || secret.Kind != yaml.MappingNode {
		return nil // secret 缺省=无凭据声明（provider.md：四要素可空）
	}
	src := mapValue(secret, "source")
	if src == nil || src.Kind != yaml.ScalarNode || src.Value == "" {
		return nil
	}
	for _, p := range credentialSourcePrefixes {
		if hasPrefix(src.Value, p) {
			return nil
		}
	}
	return fmt.Errorf("%w: auth.secret.source=%q", ErrCredentialSource, src.Value)
}

// userTokenRefsSource User.auth.tokenRefs[] 逐条引用式前缀闸（#169 登录协议声明面）：
// 每条 tokenRef 须为 secret:/env:/vault:/keychain: 前缀之一——明文 token 直写=拒绝入库。
// tokenRefs 缺省/空=无登录凭据声明。
func userTokenRefsSource(doc *yaml.Node) error {
	spec := mapValue(doc, "spec")
	if spec == nil {
		return nil
	}
	auth := mapValue(spec, schemelib.UserFieldAuth)
	if auth == nil || auth.Kind != yaml.MappingNode {
		return nil
	}
	refs := mapValue(auth, "tokenRefs")
	if refs == nil || refs.Kind != yaml.SequenceNode {
		return nil // 缺省=无凭据声明
	}
	for _, it := range refs.Content {
		if it.Kind != yaml.ScalarNode || it.Value == "" {
			continue // 非标量/空条目形状归 scheme 准入，此处不重复判
		}
		ok := hasPrefix(it.Value, "connector:") // connector:<name>:<op> 实时认证形态（stand-user-system#3；不落值不解析，形态本身零明文）
		if !ok {
			for _, p := range credentialSourcePrefixes {
				if hasPrefix(it.Value, p) {
					ok = true
					break
				}
			}
		}
		if !ok {
			return fmt.Errorf("%w: auth.tokenRefs[]=%q", ErrCredentialSource, it.Value)
		}
	}
	return nil
}

func hasPrefix(s, p string) bool { return len(s) >= len(p) && s[:len(p)] == p }
