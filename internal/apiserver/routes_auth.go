// routes_auth.go —— #254 控制台 SSO 登录路由（authentik 授权码 + PKCE）。
//
// 端点（浏览器导航面；与 POST /v1/users/login 的 builtin token 面并存，不替换）：
//
//	GET /v1/auth/login-url   JSON {url,state}（控制台登录页取跳转地址）
//	GET /v1/auth/login       302 → authentik authorize
//	GET /v1/auth/callback    授权码回跳：exchange→写现有会话账→Set-Cookie→回跳控制台
//	GET /v1/auth/logout      清会话 + 302 → authentik end-session（未配置=回控制台）
//	POST /v1/auth/logout     JSON {loggedOut,logoutUrl}（控制台退出按钮）
//
// 登录态=usersys 现有会话账本（零新会话存储）；登录后主体进 X-Core-Subject（见
// withSessionSubject——带票请求在未显式携带主体头时由会话注入 user/groups/roles）。
// 错误词形可见：配置缺口 503、state 无效 400、IdP 兑换失败 502——不静默降级匿名。
package apiserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
)

// WithAuthentik 注入 SSO 认证源与声明读取口面（cfg 每次登录发起现读——User.spec.auth.idp /
// ConnectorOps 热 apply 即生效；cfg 返回 nil=面未声明，路由诚实 503）。
func WithAuthentik(src *usersys.Authentik, cfg func() (*usersys.AuthentikConfig, error)) Option {
	return func(o *options) { o.authn = src; o.authnCfg = cfg }
}

// authnFor 取认证源并按声明面现配（配置缺口=显式错误，不猜测端点）。
func authnFor(d *deps) (*usersys.Authentik, error) {
	if d.o == nil || d.o.usersLedger == nil {
		return nil, fmt.Errorf("%w: 用户面未配置（usersys 会话账本缺席——SSO 登录不可用）", usersys.ErrAuthConfig)
	}
	a := d.o.authn
	if a == nil {
		return nil, fmt.Errorf("%w: SSO 认证源未装配（cored 未注入 authentik 认证源）", usersys.ErrAuthConfig)
	}
	if d.o.authnCfg != nil {
		cfg, err := d.o.authnCfg()
		if err != nil {
			return nil, err
		}
		if cfg != nil {
			a.Configure(*cfg)
		}
	}
	return a, nil
}

// authErrStatus SSO 错误 → HTTP 状态码（词形可见；不把 IdP 失败伪装成本地拒绝）。
func authErrStatus(err error) int {
	switch {
	case errorsIs(err, usersys.ErrAuthConfig), errorsIs(err, usersys.ErrSessionUnavailable):
		return http.StatusServiceUnavailable
	case errorsIs(err, usersys.ErrAuthState):
		return http.StatusBadRequest
	case errorsIs(err, usersys.ErrAuthExchange):
		return http.StatusBadGateway
	case errorsIs(err, usersys.ErrUnauthorized):
		return http.StatusUnauthorized
	default:
		return http.StatusInternalServerError
	}
}

// registerAuthRoutes SSO 登录四端点注册（面恒注册；装配/声明缺席=诚实 503）。
func registerAuthRoutes(d *deps, mux *http.ServeMux) {
	writeErr := func(w http.ResponseWriter, code int, err error) {
		writeJSON(w, code, map[string]any{"error": err.Error()})
	}
	// callback 是浏览器导航：默认 302 回登录页带 error 词；显式 format=json 供测试/API 调用。
	callbackErr := func(w http.ResponseWriter, r *http.Request, err error) {
		if r.URL.Query().Get("format") == "json" || strings.Contains(r.Header.Get("Accept"), "application/json") {
			writeErr(w, authErrStatus(err), err)
			return
		}
		http.Redirect(w, r, "/#/login?error="+url.QueryEscape(err.Error()), http.StatusFound)
	}
	beginLogin := func(w http.ResponseWriter, r *http.Request) (string, bool) {
		a, err := authnFor(d)
		if err != nil {
			writeErr(w, authErrStatus(err), err)
			return "", false
		}
		redirectAfter := r.URL.Query().Get("redirectAfter")
		if redirectAfter == "" {
			redirectAfter = r.URL.Query().Get("next")
		}
		u, state, err := a.Begin(redirectAfter)
		if err != nil {
			writeErr(w, authErrStatus(err), err)
			return "", false
		}
		if r.URL.Query().Get("format") == "json" || strings.Contains(r.Header.Get("Accept"), "application/json") {
			writeJSON(w, http.StatusOK, map[string]any{"url": u, "state": state})
			return u, true
		}
		return u, true
	}

	mux.HandleFunc("GET /v1/auth/login-url", func(w http.ResponseWriter, r *http.Request) {
		beginLogin(w, r)
	})
	mux.HandleFunc("GET /v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		u, ok := beginLogin(w, r)
		if !ok {
			return
		}
		http.Redirect(w, r, u, http.StatusFound)
	})
	// auth/status 登录态读面（控制台首帧判「SSO 已配置」——已配置时未登录写面不落
	// 单操作员缺省主体，交服务端匿名判定拒绝；单机未配 SSO=既有缺省路径不变）。
	mux.HandleFunc("GET /v1/auth/status", func(w http.ResponseWriter, r *http.Request) {
		out := map[string]any{"configured": false, "authenticated": false}
		if d.o != nil && d.o.authn != nil && d.o.authnCfg != nil {
			// 声明在场=configured（即便配置有缺口也保持 true——否则控制台会退回缺省
			// 操作员主体，把「SSO 配错了」变成匿名写面放行；缺口在登录时 503 显式可见）。
			if cfg, err := d.o.authnCfg(); err == nil && cfg != nil {
				d.o.authn.Configure(*cfg)
				out["configured"] = true
			}
		}
		// #307：env-token 鉴权形态显式出账（tokenAuth=部署是否启用 CORE_SYSTEM_AUTH_TOKEN；
		// tokenAuthed=本请求凭 cookie/Bearer/?token= 已过 token 闸）——控制台登录页据此
		// 分辨「token 真被消费」与「鉴权关断部署 probe 空放」，顶栏登录态不再假登录。
		if d.o != nil && d.o.authToken != "" {
			out["tokenAuth"] = true
			if tokenAuthenticated(r, d.o.authToken) {
				out["tokenAuthed"] = true
				// #472：env-token 会话=已认证会话（口径与写闸一致——tokenAuthed=true 而
				// authenticated=false 的自相矛盾词形不再出账；控制台写面能力判定据此放行）。
				out["authenticated"] = true
				out["user"] = EnvTokenSubject
				out["authSource"] = "env-token"
			}
		} else {
			out["tokenAuth"] = false
		}
		if d.o != nil && d.o.clientCertCA != nil {
			out["certAuth"] = true
			if certAuthenticated(r, d.o.clientCertCA, d.o.clientCertRevocations) {
				out["certAuthed"] = true
				out["authenticated"] = true
			}
		}
		out["authGate"] = authGateActive(d.o)
		if d.o != nil && d.o.usersLedger != nil {
			if sess, ok := d.o.usersLedger.Touch(usersSessionToken(r), time.Now()); ok {
				out["authenticated"] = true
				out["user"] = sess.User
				out["display"] = sess.Display
				out["roles"] = sess.Roles
				out["groups"] = sess.Groups
			}
		}
		writeJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("GET /v1/auth/callback", func(w http.ResponseWriter, r *http.Request) {
		a, err := authnFor(d)
		if err != nil {
			callbackErr(w, r, err)
			return
		}
		q := r.URL.Query()
		if e := strings.TrimSpace(q.Get("error")); e != "" {
			word := e
			if d := strings.TrimSpace(q.Get("error_description")); d != "" {
				word += " " + d
			}
			callbackErr(w, r, fmt.Errorf("%w: %s", usersys.ErrAuthExchange, word))
			return
		}
		ident, redirectAfter, err := a.Exchange(r.Context(), q.Get("code"), q.Get("state"))
		if err != nil {
			callbackErr(w, r, err)
			return
		}
		sess, err := d.o.usersLedger.LoginExternal(d.o.usersStore, *ident, time.Now())
		if err != nil {
			callbackErr(w, r, err)
			return
		}
		setUsersSessionCookie(w, sess)
		if redirectAfter == "" || !strings.HasPrefix(redirectAfter, "/") || strings.HasPrefix(redirectAfter, "//") {
			redirectAfter = "/#/home"
		}
		http.Redirect(w, r, redirectAfter, http.StatusFound)
	})
	logoutURL := func() string {
		if d.o == nil || d.o.authn == nil {
			return ""
		}
		if d.o.authnCfg != nil {
			if cfg, err := d.o.authnCfg(); err == nil && cfg != nil {
				d.o.authn.Configure(*cfg)
			}
		}
		cfg := d.o.authn.Config()
		if cfg.Validate() != nil {
			return "" // 配置不完整=本地清票即可，不拼半截 IdP URL
		}
		return d.o.authn.LogoutURL("", "/#/home")
	}
	mux.HandleFunc("GET /v1/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		if d.o != nil && d.o.usersLedger != nil {
			if err := d.o.usersLedger.Logout(usersSessionToken(r)); err != nil {
				writeErr(w, http.StatusServiceUnavailable, err)
				return
			}
		}
		clearUsersSessionCookie(w)
		if u := logoutURL(); u != "" {
			http.Redirect(w, r, u, http.StatusFound)
			return
		}
		http.Redirect(w, r, "/#/home", http.StatusFound)
	})
	mux.HandleFunc("POST /v1/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		if d.o != nil && d.o.usersLedger != nil {
			if err := d.o.usersLedger.Logout(usersSessionToken(r)); err != nil {
				writeErr(w, http.StatusServiceUnavailable, err)
				return
			}
		}
		clearUsersSessionCookie(w)
		writeJSON(w, http.StatusOK, map[string]any{"loggedOut": true, "logoutUrl": logoutURL()})
	})
}

// withSessionSubject 登录态 → X-Core-Subject：带票请求把会话主体（user/groups/roles）注入
// 请求头，覆盖客户端显式头（permission.md 规则 8：注入权归认证层，显式头不得覆盖已认证主体）。
// 证书已在场（source=cert）时不改写——证书强于会话；无票/过期=原样匿名（照判拒绝，不静默放行）。
// #463：env-token 通道同样在认证层投影主体——token 在账（Bearer/core_token cookie/?token=）
// 即全权会话（与 envTokenMeAccount 的 /v1/users/me 口径同源），合成 user/global/env-token
// 主体并带 global/admin 角色；否则 env-token 请求过闸却拿不到角色投影，权限闸对
// core/design-docs 与 global 写面全线拒判（审批落稿与 workflow 停用双双断裂）。
// usersys 会话票在场时优先（更具体的会话语义）；两者皆缺=匿名。
func withSessionSubject(next http.Handler, ledger *usersys.Ledger, me func(string) *usersys.Account, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !authenticatedSubject(r) {
			injected := false
			if ledger != nil {
				if tok := usersSessionToken(r); tok != "" {
					if sess, ok := ledger.Touch(tok, time.Now()); ok {
						subj := subjectRequest{User: sess.User, Groups: append([]string{}, sess.Groups...), Roles: append([]string{}, sess.Roles...)}
						if me != nil {
							if a := me(sess.User); a != nil {
								if len(a.Roles) > 0 {
									subj.Roles = a.Roles
								}
								if len(a.Groups) > 0 {
									subj.Groups = a.Groups
								}
							}
						}
						// #472：会话主体角色缺位时按 env-token 口径补投影——会话在账即已过统一
						// 认证闸（与写面同权），若 User 文档面 spec.roles 缺席/投影失败致 roles
						// 空，写面判定将拿到「有 ID 无角色」主体（denied write，#472 生产词形）。
						// token 同样在账=全权会话（#463 口径同源）——roles 按内置投影补齐，
						// 用户身份保持会话原值（审计留痕不换人）。
						if len(subj.Roles) == 0 && tokenAuthenticated(r, token) {
							subj.Roles = append(subj.Roles, envTokenMeAccount().Roles...)
						}
						if raw, err := json.Marshal(subj); err == nil {
							r.Header.Set(SubjectHeader, string(raw))
							r = withSubjectSource(r, SubjectSourceSession) // 认证结论：来源 session 下传审计列
							injected = true
						}
					}
				}
			}
			// #463：usersys 会话票缺席时认 env-token 会话——主体投影与 /v1/users/me
			// env-token 直通同源（routes_users.go envTokenMeAccount），避免两闸不一致。
			if !injected && tokenAuthenticated(r, token) {
				a := envTokenMeAccount()
				subj := subjectRequest{User: a.User, Roles: append([]string{}, a.Roles...), Groups: append([]string{}, a.Groups...)}
				if raw, err := json.Marshal(subj); err == nil {
					r.Header.Set(SubjectHeader, string(raw))
					r = withSubjectSource(r, SubjectSourceSession) // 同 session 来源词形下传审计列
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}
