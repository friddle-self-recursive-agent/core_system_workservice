// middleware_auth.go —— T-SEC-01 builtin env-token 鉴权中间件（写面强校验 + 秘密读面最严）。
//
// 语义（用户裁决 FINAL）：
//   - CORE_SYSTEM_AUTH_TOKEN（env）缺席 = 鉴权关闭，启动时 stderr 大字提示
//     「鉴权未启用（内网裸奔模式）——设置 CORE_SYSTEM_AUTH_TOKEN 启用」。
//   - 启用时：一切写端点（POST/PUT/PATCH/DELETE：/v1/apply、/v1/events 发布、/v1/secrets
//     POST+DELETE、/v1/drafts 写、审批动作、workflow 触发动作……=方法判别，零端点白名单）
//     必须携带 token；读面浏览保持开放（default：读开写锁）。
//   - 例外（最严）：GET /v1/secrets（秘密元数据清单——值永不回显的那一面）也要求 token。
//   - token 受理三通道：Authorization: Bearer <t> 头 / cookie core_token=<t> / 任意 GET
//     ?token=<t>（页面 GET 命中即在响应 Set-Cookie——HttpOnly+SameSite=Lax+path=/，
//     浏览器后续请求凭 cookie 免带 token）。
//   - SSO 并存（usersys 会话票有效 = 视同已认证，env-token 与 authentik 二者过一即放行）。
//   - 401 形态：API（/v1/*）回 JSON {error:"unauthorized", hint:"?token= 或 Bearer 头"}；
//     HTML 页面 GET 302 → /#/login?next=<path>（hash 路由——fragment 不回服务端）。
//   - #325：默认全站登录闸（读写同闸），豁免清单 authPublicExemptions 集中声明+测试锁定
//     （/static/*、壳页/登录页 HTML、/healthz、SSO 三端点+status——白屏是硬红线）。
package apiserver

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
)

// EnvAuthTokenName 鉴权 token 环境变量名（cored 启动注入——zero-config 缺席=鉴权关闭）。
const EnvAuthTokenName = "CORE_SYSTEM_AUTH_TOKEN"

// EnvAuthRequiredName 显式强开认证闸环境变量名（1/true 时即使未配 token 亦 fail-closed 401）。
const EnvAuthRequiredName = "CORE_SYSTEM_AUTH_REQUIRED"

// CoreTokenCookie 内置 token 模式的浏览器 cookie 名（HttpOnly，JS 不可读）。
const CoreTokenCookie = "core_token"

// authTokenDisabledNotice 鉴权关闭时的 stderr 大字提示（用户裁决原文形态）。
const authTokenDisabledNotice = "鉴权未启用（内网裸奔模式）——设置 CORE_SYSTEM_AUTH_TOKEN 启用"

// noticeOnce 只喊一次（New 在测试里被构造上百次——stderr 不灌屏；真实进程一次足够响）。
var noticeOnce sync.Once

// WithAuthToken 显式注入 builtin token（测试/装配层用；缺省走 envAuthToken）。
func WithAuthToken(tok string) Option {
	return func(o *options) { o.authToken = strings.TrimSpace(tok) }
}

// WithAuthRequired 显式开启统一认证闸（#347：即便未配 env-token 亦对非豁免路径强检 401）。
func WithAuthRequired(v bool) Option {
	return func(o *options) { o.authRequired = v }
}

// envAuthToken 读 CORE_SYSTEM_AUTH_TOKEN（trim；缺席=空串=鉴权关闭）。
func envAuthToken() string { return strings.TrimSpace(os.Getenv(EnvAuthTokenName)) }

// resolveAuthRequired 显式 Option > CORE_SYSTEM_AUTH_REQUIRED 环境变量（1/true/yes）。
func resolveAuthRequired(o *options) bool {
	if o != nil && o.authRequired {
		return true
	}
	v := strings.ToLower(strings.TrimSpace(os.Getenv(EnvAuthRequiredName)))
	return v == "1" || v == "true" || v == "yes"
}

// authGateActive #347 统一认证闸启用判据：env-token / mTLS client-cert / 显式 authRequired /
// Authentik SSO（User.spec.auth.idp 现读）/ usersys 登录凭据（User.spec.auth.tokenRefs 现读）
// 任一在册即启用全站读写同闸；全部缺席才视作单机免鉴权模式。
func authGateActive(o *options) bool {
	if o == nil {
		return false
	}
	if o.authToken != "" || o.clientCertCA != nil || o.authRequired ||
		(o.builtinRootEnabled != nil && o.builtinRootEnabled()) {
		return true
	}
	if o.authn != nil && o.authnCfg != nil {
		if cfg, err := o.authnCfg(); err == nil && cfg != nil {
			return true
		}
	}
	if o.usersLedger != nil && o.usersRefs != nil {
		exp := o.usersRefs("user/global/" + usersys.LoginSubject)
		if len(exp.Values) > 0 || len(exp.ConnectorRefs) > 0 {
			return true
		}
	}
	return false
}

// resolveAuthToken New 装配期取生效 token：显式 Option > env；无任何鉴权源在册才喊话裸奔模式。
func resolveAuthToken(o *options) string {
	if o != nil && o.authToken != "" {
		return o.authToken
	}
	tok := envAuthToken()
	if tok == "" && !authGateActive(o) {
		noticeOnce.Do(func() {
			fmt.Fprintf(os.Stderr, "cored: %s\n", authTokenDisabledNotice)
		})
	}
	return tok
}

// requestToken 请求携带的候选 token（三通道按序：Bearer 头 > cookie > ?token= 查询参）。
func requestToken(r *http.Request) string {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if rest, ok := strings.CutPrefix(h, "Bearer "); ok {
		if t := strings.TrimSpace(rest); t != "" {
			return t
		}
	}
	if c, err := r.Cookie(CoreTokenCookie); err == nil && c.Value != "" {
		return c.Value
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
}

// ssoAuthenticated SSO 并存判定：usersys 会话票有效 = 已认证（env-token 与 authentik 过一即可）。
func ssoAuthenticated(r *http.Request, ledger *usersys.Ledger) bool {
	if ledger == nil {
		return false
	}
	tok := usersSessionToken(r)
	if tok == "" {
		return false
	}
	_, ok := ledger.Touch(tok, time.Now())
	return ok
}

// tokenAuthenticated 三通道任一命中生效 token = 已认证。
func tokenAuthenticated(r *http.Request, token string) bool {
	return token != "" && requestToken(r) == token
}

// authPublicExemptions —— #325 全站登录闸豁免清单（集中一处声明；改动在此一处+测试锁定）。
// 白屏是硬红线：SPA hash 路由的壳页 HTML 与 /static chunk 一旦被闸拦截=白屏——新增静态
// 前缀必须补进本清单并被 Test325ExemptionListLocked 锁定。
// 形态语义：带尾 / 的条目按前缀匹配，其余按路径全等匹配。
var authPublicExemptions = []string{
	"/healthz",           // 存活探针（负载均衡/k8s probe——零凭据可达）
	"/static/",           // 静态产物（css/js/字体/图片 chunk）——被闸拦截=白屏
	"/",                  // 域名根=控制台壳页（GET /{$} 同 /console）——登录页 HTML 本体的宿主文档
	"/console",           // 控制台壳页（/#/login 等 hash 路由的载体；fragment 不回服务端）
	"/v1/auth/status",    // 登录页/顶栏登录态探测（tokenAuth/tokenAuthed 出账——未登录也要能读）
	"/v1/auth/login",     // SSO 跳转入口（302 → IdP）
	"/v1/auth/login-url", // SSO 跳转地址读面（登录页取 authorize URL）
	"/v1/auth/callback",  // SSO 回调（授权码兑换→换会话——回调请求天然无票）
}

// navigationExempt 本路径是否落在 #325 全站登录闸豁免清单内（形态见 authPublicExemptions）。
// 带尾 / 的前缀条目要求 len>1（"/" 是壳页全等条目，绝不能当根前缀豁免——否则全闸失效）。
func navigationExempt(path string) bool {
	for _, e := range authPublicExemptions {
		if len(e) > 1 && strings.HasSuffix(e, "/") {
			if strings.HasPrefix(path, e) {
				return true
			}
		} else if path == e {
			return true
		}
	}
	return false
}

// authRequired 本请求是否落在闸内。#325 口径反转（相对 #307 读开写锁）：默认全站登录闸——
// 读写同闸（不存在「能看不能操作」的半开态）；仅 authPublicExemptions 豁免清单与
// POST /v1/users/login 登录受理口（#307 既有豁免——闸先拦=鸡生蛋死锁）放行。
func authRequired(r *http.Request) bool {
	if navigationExempt(r.URL.Path) {
		return false
	}
	if r.Method == http.MethodPost && r.URL.Path == "/v1/users/login" {
		return false
	}
	return true
}

// surfaceHostRequest 宿主/连接器面请求：由路由自身校验机械 host token（不是用户
// 会话 Cookie），不走用户登录闸，避免 worker 在无交互场景被 401 拦死。
func surfaceHostRequest(r *http.Request) bool {
	if strings.HasPrefix(r.URL.Path, "/v1/surface-hosts/") {
		return true
	}
	if r.Method == http.MethodPost && (r.URL.Path == "/v1/surfaces/requests" || r.URL.Path == "/v1/provider-work/ingest") {
		return true
	}
	return false
}

// withTokenAuth builtin env-token 鉴权中间件（token=="" = 鉴权关闭，原样透传零翻转）。
// 页面 GET ?token= 命中时在响应里 Set-Cookie（HttpOnly+SameSite=Lax+path=/）——浏览器
// 落 cookie 后续免带 token；API 调用方走 Bearer 头则零副作用。
func withTokenAuth(next http.Handler, token string, ledger *usersys.Ledger) http.Handler {
	return withTokenAuthCert(next, token, ledger, nil)
}

// withTokenAuthCert 同 withTokenAuth + #269 client-cert 通路（certAuth 非 nil 时：有效
// client cert=写面过闸——与 token/session 三选一并存）。
// setCoreTokenCookie 落 core_token cookie（HttpOnly+SameSite=Lax+path=/，30 天）。
// #307：包级单点——middleware 通路与 POST /v1/users/login 的 env-token 通路共用同一形态。
func setCoreTokenCookie(w http.ResponseWriter, t string) {
	http.SetCookie(w, &http.Cookie{
		Name: CoreTokenCookie, Value: t, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
		MaxAge: 30 * 24 * 3600, // 30 天长效——token 本身不轮换，cookie 随它
	})
}

func withTokenAuthCert(next http.Handler, token string, ledger *usersys.Ledger, certAuth func(*http.Request) bool) http.Handler {
	return withAuthGate(next, token, ledger, certAuth, func() bool {
		return token != "" || certAuth != nil
	})
}

// withAuthGate #347 统一认证闸中间件：env-token / mTLS client-cert / Authentik SSO /
// usersys 登录凭据 / authRequired 任一激活即对非豁免路径强检认证（读面与写面同闸）。
// 仅全部鉴权源缺席时透传（单机免鉴权模式零翻转）。
func withAuthGate(next http.Handler, token string, ledger *usersys.Ledger, certAuth func(*http.Request) bool, gateActive func() bool) http.Handler {
	setTokenCookie := setCoreTokenCookie
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// ?token= 命中：无论读写都在响应落 cookie（GET 页面访问是浏览器落 cookie 的主通路）。
		if token != "" {
			if q := strings.TrimSpace(r.URL.Query().Get("token")); q != "" && q == token {
				setTokenCookie(w, token)
			}
		}
		// 豁免路径、登录受理口与宿主机械凭据面直通（免查动态 auth 源，零开销防死锁）。
		if !authRequired(r) || surfaceHostRequest(r) {
			next.ServeHTTP(w, r)
			return
		}
		if gateActive == nil || !gateActive() {
			next.ServeHTTP(w, r)
			return
		}
		if tokenAuthenticated(r, token) || ssoAuthenticated(r, ledger) || (certAuth != nil && certAuth(r)) {
			next.ServeHTTP(w, r)
			return
		}
		// 拒绝形态分立：API 401 JSON；HTML 页面 GET 302 → 登录页带 next。
		if strings.HasPrefix(r.URL.Path, "/v1/") || r.URL.Path == "/healthz" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error": "unauthorized",
				"hint":  "?token= 或 Bearer 头 / 会话 Cookie / client cert",
			})
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error": "unauthorized",
				"hint":  "?token= 或 Bearer 头 / 会话 Cookie / client cert",
			})
			return
		}
		next2 := r.URL.Path
		if q := r.URL.RawQuery; q != "" {
			// 换 token 通道后原查询参不再必要（避免 token 本身驻留 URL），但保留非 token 参数。
			pq := r.URL.Query()
			pq.Del("token")
			if enc := pq.Encode(); enc != "" {
				next2 += "?" + enc
			}
		}
		http.Redirect(w, r, "/#/login?next="+next2, http.StatusFound)
	})
}
