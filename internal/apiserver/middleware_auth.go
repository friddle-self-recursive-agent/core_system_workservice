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
//   - 401 词形：API（/v1/*）回 JSON {error:"unauthorized", hint:"?token= 或 Bearer 头"}；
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

// CoreTokenCookie 内置 token 模式的浏览器 cookie 名（HttpOnly，JS 不可读）。
const CoreTokenCookie = "core_token"

// authTokenDisabledNotice 鉴权关闭时的 stderr 大字提示（用户裁决原文词形）。
const authTokenDisabledNotice = "鉴权未启用（内网裸奔模式）——设置 CORE_SYSTEM_AUTH_TOKEN 启用"

// noticeOnce 只喊一次（New 在测试里被构造上百次——stderr 不灌屏；真实进程一次足够响）。
var noticeOnce sync.Once

// WithAuthToken 显式注入 builtin token（测试/装配层用；缺省走 envAuthToken）。
func WithAuthToken(tok string) Option {
	return func(o *options) { o.authToken = strings.TrimSpace(tok) }
}

// envAuthToken 读 CORE_SYSTEM_AUTH_TOKEN（trim；缺席=空串=鉴权关闭）。
func envAuthToken() string { return strings.TrimSpace(os.Getenv(EnvAuthTokenName)) }

// resolveAuthToken New 装配期取生效 token：显式 Option > env；两边都空=鉴权关闭并喊话。
func resolveAuthToken(o *options) string {
	if o != nil && o.authToken != "" {
		return o.authToken
	}
	tok := envAuthToken()
	if tok == "" {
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
// 词形语义：带尾 / 的条目按前缀匹配，其余按路径全等匹配。
var authPublicExemptions = []string{
	"/healthz",         // 存活探针（负载均衡/k8s probe——零凭据可达）
	"/static/",         // 静态产物（css/js/字体/图片 chunk）——被闸拦截=白屏
	"/",                // 域名根=控制台壳页（GET /{$} 同 /console）——登录页 HTML 本体的宿主文档
	"/console",         // 控制台壳页（/#/login 等 hash 路由的载体；fragment 不回服务端）
	"/v1/auth/status",  // 登录页/顶栏登录态探测（tokenAuth/tokenAuthed 出账——未登录也要能读）
	"/v1/auth/login",   // SSO 跳转入口（302 → IdP）
	"/v1/auth/login-url", // SSO 跳转地址读面（登录页取 authorize URL）
	"/v1/auth/callback",  // SSO 回调（授权码兑换→换会话——回调请求天然无票）
}

// navigationExempt 本路径是否落在 #325 全站登录闸豁免清单内（词形见 authPublicExemptions）。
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

// withTokenAuth builtin env-token 鉴权中间件（token=="" = 鉴权关闭，原样透传零翻转）。
// 页面 GET ?token= 命中时在响应里 Set-Cookie（HttpOnly+SameSite=Lax+path=/）——浏览器
// 落 cookie 后续免带 token；API 调用方走 Bearer 头则零副作用。
func withTokenAuth(next http.Handler, token string, ledger *usersys.Ledger) http.Handler {
	return withTokenAuthCert(next, token, ledger, nil)
}

// withTokenAuthCert 同 withTokenAuth + #269 client-cert 通路（certAuth 非 nil 时：有效
// client cert=写面过闸——与 token/session 三选一并存）。
// setCoreTokenCookie 落 core_token cookie（HttpOnly+SameSite=Lax+path=/，30 天）。
// #307：包级单点——middleware 通路与 POST /v1/users/login 的 env-token 通路共用同一词形。
func setCoreTokenCookie(w http.ResponseWriter, t string) {
	http.SetCookie(w, &http.Cookie{
		Name: CoreTokenCookie, Value: t, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
		MaxAge: 30 * 24 * 3600, // 30 天长效——token 本身不轮换，cookie 随它
	})
}

func withTokenAuthCert(next http.Handler, token string, ledger *usersys.Ledger, certAuth func(*http.Request) bool) http.Handler {
	if token == "" {
		return next // 鉴权关闭（内网裸奔模式）：中间件零翻转
	}
	setTokenCookie := setCoreTokenCookie
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// ?token= 命中：无论读写都在响应落 cookie（GET 页面访问是浏览器落 cookie 的主通路）。
		if q := strings.TrimSpace(r.URL.Query().Get("token")); q != "" && q == token {
			setTokenCookie(w, token)
		}
		if !authRequired(r) || tokenAuthenticated(r, token) || ssoAuthenticated(r, ledger) || (certAuth != nil && certAuth(r)) ||
			// #307：登录面豁免——POST /v1/users/login 本身就是凭据受理口（env-token 直通在
			// handler 内校验 cred==token；凭据错误=503/401 原词），闸先拦=鸡生蛋死锁。
			(r.Method == http.MethodPost && r.URL.Path == "/v1/users/login") {
			next.ServeHTTP(w, r)
			return
		}
		// 拒绝词形分立：API 401 JSON；HTML 页面 GET 302 → 登录页带 next。
		if strings.HasPrefix(r.URL.Path, "/v1/") || r.URL.Path == "/healthz" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error": "unauthorized",
				"hint":  "?token= 或 Bearer 头",
			})
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error": "unauthorized",
				"hint":  "?token= 或 Bearer 头",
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
