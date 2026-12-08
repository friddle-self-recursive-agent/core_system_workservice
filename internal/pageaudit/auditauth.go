// auditauth.go —— 审计会话认证面（#390：audit chromium 不带认证凭据，被 #325/#347
// 统一认证闸拦截 → 登录页 → 45s 渲染失败判负）。
//
// 认证机制选择（对齐 internal/apiserver/middleware_auth.go 的三通道受理）：cookie
// core_token=<t>（服务端 requestToken 第二通道）。选 cookie 而非 ?token= URL 参数：
//   - SPA hash 路由逐页导航不重复带参数、URL 不落 token（历史记录/报告词形零明文）；
//   - 服务端对页面 GET ?token= 命中即 Set-Cookie——cookie 是该闸的会话载体，注入一次全站生效。
//
// 凭据来源：bootstrap token（运行实例自身启动 env CORE_SYSTEM_AUTH_TOKEN）——本机审计
// 本机天然有权；显式声明位 auditAuth.tokenRef（secret:/env: 引用式，明文不落日志不落声明）。
package pageaudit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
)

// EnvAuthTokenName bootstrap token 环境变量名（与 apiserver.EnvAuthTokenName 同一词形；
// 本包不 import apiserver——apiserver 反向依赖 pageaudit，环。改动须两处同拍）。
const EnvAuthTokenName = "CORE_SYSTEM_AUTH_TOKEN"

// CoreTokenCookieName 内置 token 模式的浏览器 cookie 名（与 apiserver.CoreTokenCookie 同词形）。
const CoreTokenCookieName = "core_token"

// BootstrapTokenCookie 从运行实例自身 bootstrap token 组鉴权 cookie 词形
//（"core_token=<t>"）；token 未设=空串（鉴权关断部署，匿名即可达，无需注入）。
// token 值只进 CDP Network.setCookie，不进日志/报告/错误词形。
func BootstrapTokenCookie() string {
	tok := strings.TrimSpace(os.Getenv(EnvAuthTokenName))
	if tok == "" {
		return ""
	}
	return CoreTokenCookieName + "=" + tok
}

// AuditAuthSpec 审计会话认证声明词形（enumerate-pages / audit-pages params 增设位）：
//
//	auditAuth: {tokenRef: secret:page-audit/console-token}
//
// tokenRef 走引用式（secret:/env:，connectors.ResolveSecret 前缀契约）；装配层解析成
// cookie 注入渲染面，声明与日志零明文。缺省（auditAuth 整体缺席）= 取运行实例自身
// bootstrap token——本机审计本机，天然有权。
type AuditAuthSpec struct {
	TokenRef string `json:"tokenRef,omitempty" yaml:"tokenRef,omitempty"`
}

// ErrAuditAuthMissing 认证失败显式词形（401/登录页命中时返回——取代笼统「未渲染」）。
var ErrAuditAuthMissing = errors.New("审计会话缺认证凭据（401）——检查 auditAuth 配置")

// AuthMissingFinding 认证失败判定词形（逐页报告 finding 版）。
func AuthMissingFinding(route, evidence string) JudgeFinding {
	return JudgeFinding{
		Dimension: "auth", Severity: "P0",
		What:       ErrAuditAuthMissing.Error(),
		Evidence:   fmt.Sprintf("%s：%s", route, evidence),
		DesignRef:  "rule/rule_ux.md#R-UX-4",
		Acceptance: "审计渲染面携带有效凭据（auditAuth/bootstrap token）后控制台页正常渲染主内容",
	}
}

// loginProbeJS 登录页探测（纯 DOM/URL 判定，零网络）：命中控制台登录页特征
//（[data-cc-login="1"] 宿主或 #/login hash 路由）= 渲染面被认证闸拦在门外。
const loginProbeJS = `(function(){
  var el=document.querySelector('[data-cc-login="1"]');
  var h=String(location.hash||'');
  return {login:!!el||h.indexOf('#/login')===0, hash:h,
    textLen:((document.body&&document.body.innerText)||'').replace(/\s+/g,' ').trim().length};
})()`

// LoginProbe 登录页探测回执。
type LoginProbe struct {
	Login   bool   `json:"login"`
	Hash    string `json:"hash"`
	TextLen int    `json:"textLen"`
}

// ProbeLogin 当前页是否为登录页（探测失败不误报——login=false 并由调用方继续正常判定）。
func (b *Browser) ProbeLogin(ctx context.Context) LoginProbe {
	var p LoginProbe
	if err := b.EvalJSON(ctx, loginProbeJS, &p); err != nil {
		return LoginProbe{}
	}
	return p
}

// LoginEvidence 探测 → 证据词形（不含任何凭据明文）。
func (p LoginProbe) LoginEvidence() string {
	return fmt.Sprintf("命中登录页（hash=%s，可见文本 %d 字符）——认证闸拦截匿名渲染面", p.Hash, p.TextLen)
}
