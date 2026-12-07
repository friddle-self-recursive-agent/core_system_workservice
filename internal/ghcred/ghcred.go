// Package ghcred —— GitHub 凭据面统一解析（issue #329：承接 #300 遗留——废除裸
// GH_TOKEN env 依赖，改走 scheme/config 声明 secretRef → provider/secrets-db 解析
// → 内存持有）。
//
// 纪律（R-ENG-15 显式失败、provider.md 规则 2 引用式取值）：
//   - 声明面 secretRef 非空 → connectors.ResolveSecret（secret:/env: 引用）取真值；
//     解析失败/空值 = 显式错误，绝不静默降级成空凭据或裸 env。
//   - 兼容期：声明面缺 secretRef 才回退进程 env GH_TOKEN，且返回注记「env 降级」
//     供日志/诊断面显式可见，不冒充正规通路。
//   - 声明面缺 ref 且 env 缺席 = 未认证降级注记（REST 直连公开仓/httptest 可跑，不静默）；
package ghcred

import (
	"fmt"
	"os"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
)

const (
	// DefaultSecretRef 缺省声明引用（部署侧 secretstore 名 cored-gh-token；零明文入库）。
	DefaultSecretRef = "secret:cored-gh-token"
	// EnvFallbackVar 兼容期裸 env 名（仅在声明面缺 secretRef 时回退）。
	EnvFallbackVar = "GH_TOKEN"
	// EnvDegradeNote env 降级注记词形（显式可见——不冒充 secretRef 正规通路）。
	EnvDegradeNote = "env 降级（GH_TOKEN；声明面缺 secretRef）"
)

// Resolver 一次 GH 凭据解析的装配快照（装配层注入 SecretStore + scheme 声明值）。
// Getenv 缺省 os.Getenv（测试可注入假体——零真实进程 env 依赖的硬验收面）。
type Resolver struct {
	SecretRef string                 // 声明面引用式取值（secret:cored-gh-token / env:GH_TOKEN）；裸名默认补 secret:
	Secrets   connectors.SecretStore // 部署侧秘密库（nil=secret: 引用缺口可见报错）
	Getenv    func(string) string    // 缺省 os.Getenv
}

// NormalizeRef 引用式归一：裸名（无前缀）按 secret:<name> 处理；已有 secret:/env: 原样。
// 其余前缀（vault:/keychain:）交 ResolveSecret 显式拒绝（declared-deferred）。
func NormalizeRef(ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	if strings.HasPrefix(ref, "secret:") || strings.HasPrefix(ref, "env:") ||
		strings.HasPrefix(ref, "vault:") || strings.HasPrefix(ref, "keychain:") {
		return ref
	}
	return "secret:" + ref
}

// Token 取一次凭据，返回 (token, sourceNote, err)：
//   - sourceNote 标明取用通路（secretRef=<ref> / env 降级注记）；成功时非空。
//   - err 非空即显式失败（R-ENG-15）——调用方不得拿空 token 冒充可用。
func (r Resolver) Token() (string, string, error) {
	getenv := r.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	ref := NormalizeRef(r.SecretRef)
	if ref != "" {
		tok, err := connectors.ResolveSecret(ref, r.Secrets, getenv)
		if err != nil {
			return "", "", fmt.Errorf("GH 凭据解析失败（secretRef=%s）：%w", ref, err)
		}
		if strings.TrimSpace(tok) == "" {
			return "", "", fmt.Errorf("GH 凭据解析为空（secretRef=%s）——显式失败不静默", ref)
		}
		return strings.TrimSpace(tok), "secretRef=" + ref, nil
	}
	// 兼容期：声明面缺 ref 才回退裸 env，且返回降级注记显式可见。
	if tok := strings.TrimSpace(getenv(EnvFallbackVar)); tok != "" {
		return tok, EnvDegradeNote, nil
	}
	// 兼容期：声明面缺 ref 且 env 缺席 → 未认证降级（显式注记，不静默；REST 直连仍可用——
	// #321 既有口径：httptest/公开仓读路零凭据可跑，note 照实标出未认证限频面）。
	return "", "凭据缺席（secretRef 未声明且 env GH_TOKEN 未设——未认证限频面）", nil
}

// SecretRefFromRuntime 从 scheme spec.runtime.ghIssueWatch.secretRef 读声明值（缺席=空串=env 降级兼容期）。
func SecretRefFromRuntime(runtime map[string]any) string {
	if runtime == nil {
		return ""
	}
	m, _ := runtime["ghIssueWatch"].(map[string]any)
	ref, _ := m["secretRef"].(string)
	return strings.TrimSpace(ref)
}
