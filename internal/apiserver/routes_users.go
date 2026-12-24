// routes_users.go —— builtin-user-system 基础协议路由（#169 用户提报：登录/绑定/
// 通知管理三面的 HTTP 投影；internal/usersys 判定+文档面 Apply 入库+既有发布面留痕）。
//
// 端点（登录面读恒开——会话 cookie HttpOnly；绑定/偏好读面恒开，写面随 --allow-apply 同门）：
//
//	POST /v1/users/login                  token 登录（凭据零明文回显——回执只出主体与会话元数据）
//	POST /v1/users/logout                 注销（幂等）
//	GET  /v1/users/me                     现登录主体投影
//	GET  /v1/users/bindings               绑定清单（UserBinding 账投影）
//	POST /v1/users/bindings               创建绑定（一个渠道一种绑定——冲突 409）
//	DELETE /v1/users/bindings/{kind}      撤销绑定（在册才撤；不在册=404）
//	GET  /v1/users/notify-prefs           本人通知偏好
//	PUT  /v1/users/notify-prefs           编辑本人偏好（形态闸 400；写面门控同 apply）
package apiserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// WithUsers 注入用户系统三面（usersys.Ledger + UsersStore 文档入库 + 凭据期望/主体投影；
// ledger/store 任一 nil=面缺席 503——与既有可选面同口径：面注册但能力缺席，关断口径可见）。
// refs 产物=usersys.Expectation（Values=secret:/env: 解析值集；ConnectorRefs=connector:
// 形态实时引用——stand-user-system#3，判定在 Ledger.LoginRefs，face 缺席=一律不命中）。
func WithUsers(l *usersys.Ledger, st UsersStore, refs func(user string) usersys.Expectation, me func(user string) *usersys.Account) Option {
	return func(o *options) { o.usersLedger = l; o.usersStore = st; o.usersRefs = refs; o.usersMe = me }
}

// NewUsersStore 三面文档入库口面构造（cored 装配注入；零旁路——写路径恒走 apply 管线）。
func NewUsersStore(objects ObjectSource, applier Applier, pub PublisherFace, sch *scheme.Scheme) UsersStore {
	return &userDocStore{objects: objects, applier: applier, pub: pub, sch: sch}
}

// UsersStore 三面文档入库口面（userDocStore 满足；接口化便于测试注入假体）。
type UsersStore interface {
	UpsertBinding(name string, b usersys.Binding) error
	ListBindings() ([]usersys.Binding, error)
	UpsertPrefs(p usersys.Prefs) error
	GetPrefs(user string) (usersys.Prefs, bool, error)
	TouchLastSeen(user string, at time.Time) error
	Publish(typ, user, dedupKey, level string)
}

// userDocStore UsersStore 的文档面实现（ObjectSource 读 + Applier 写 + PublisherFace 事件；
// 全走既有管线零旁路——Apply 三步闸门 + 类型注册校验 + event_log 归档同主干）。
type userDocStore struct {
	objects ObjectSource
	applier Applier
	pub     PublisherFace
	sch     *scheme.Scheme
}

func (u *userDocStore) ctx() context.Context { return context.Background() }

func userDocument(name, kind string, spec, status any) ([]byte, error) {
	return yaml.Marshal(map[string]any{schemelib.EnvelopeFieldApiVersion: "core/v1", schemelib.EnvelopeFieldKind: kind, schemelib.EnvelopeFieldMetadata: map[string]string{"name": name, "scope": "global"}, schemelib.EnvelopeFieldSpec: spec, "status": status})
}

func bindingYAML(name string, b usersys.Binding) ([]byte, error) {
	return userDocument(name, schemelib.KindUserBinding,
		schemelib.UserBindingSpec{User: b.User, Kind: schemelib.UserBindingSpecKind(b.Kind), Ref: b.Ref, BoundBy: b.BoundBy},
		schemelib.UserBindingStatus{Active: &b.Active, BoundAt: b.BoundAt})
}

func prefsYAML(p usersys.Prefs) ([]byte, error) {
	spec := schemelib.NotificationPreferenceSpec{User: p.User, MinLevel: schemelib.NotificationPreferenceSpecMinLevel(p.MinLevel)}
	for _, c := range p.Channels {
		spec.Channels = append(spec.Channels, schemelib.NotificationPreferenceSpecChannelsItem{Kind: schemelib.NotificationPreferenceSpecChannelsItemKind(c.Kind), Route: c.Route})
	}
	if p.QuietFrom != "" && p.QuietTo != "" {
		spec.QuietHours = &schemelib.NotificationPreferenceSpecQuietHours{From: p.QuietFrom, To: p.QuietTo}
	}
	return userDocument(prefsObjName(p.User), schemelib.KindNotificationPreference, spec, schemelib.NotificationPreferenceStatus{UpdatedAt: p.UpdatedAt})
}

func (u *userDocStore) UpsertBinding(name string, b usersys.Binding) error {
	if u.applier == nil {
		return fmt.Errorf("usersys: 写路径未开启（cored 缺 --allow-apply）")
	}
	raw, err := bindingYAML(name, b)
	if err != nil {
		return err
	}
	obj := &repository.Object{
		Kind: schemelib.KindUserBinding, Scope: "global", Name: name,
		ResourceVersion: u.currentRV(schemelib.KindUserBinding, "global", name),
		Content:         raw,
	}
	_, err = u.applier.Apply(u.ctx(), obj, apply.Options{FieldManager: "usersys:binding"})
	return err
}

func (u *userDocStore) ListBindings() ([]usersys.Binding, error) {
	if u.objects == nil {
		return nil, fmt.Errorf("usersys: 对象存储未配置")
	}
	objs, err := listMetaOrList(u.objects, u.ctx(), schemelib.KindUserBinding, "global")
	if err != nil {
		return nil, err
	}
	out := make([]usersys.Binding, 0, len(objs))
	for _, o := range objs {
		b, perr := parseBindingDoc(o.Content)
		if perr != nil {
			continue // 解析不了的单行跳过（lint 面 spec 闸已报；投影不炸）
		}
		out = append(out, b)
	}
	return out, nil
}

func (u *userDocStore) UpsertPrefs(p usersys.Prefs) error {
	if u.applier == nil {
		return fmt.Errorf("usersys: 写路径未开启（cored 缺 --allow-apply）")
	}
	name := prefsObjName(p.User)
	raw, err := prefsYAML(p)
	if err != nil {
		return err
	}
	obj := &repository.Object{
		Kind: schemelib.KindNotificationPreference, Scope: "global", Name: name,
		ResourceVersion: u.currentRV(schemelib.KindNotificationPreference, "global", name),
		Content:         raw,
	}
	_, err = u.applier.Apply(u.ctx(), obj, apply.Options{FieldManager: "usersys:prefs"})
	return err
}

func (u *userDocStore) GetPrefs(user string) (usersys.Prefs, bool, error) {
	if u.objects == nil {
		return usersys.Prefs{}, false, fmt.Errorf("usersys: 对象存储未配置")
	}
	o, err := u.objects.Get(u.ctx(), schemelib.KindNotificationPreference, "global", prefsObjName(user))
	if err != nil {
		if errorsIsNotFound(err) {
			return usersys.Prefs{}, false, nil // 缺席=未配置
		}
		return usersys.Prefs{}, false, err
	}
	p, perr := parsePrefsDoc(o.Content)
	if perr != nil {
		return usersys.Prefs{}, false, perr
	}
	return p, true, nil
}

func (u *userDocStore) TouchLastSeen(user string, at time.Time) error {
	if u.objects == nil || u.applier == nil {
		return fmt.Errorf("usersys: 文档面/写路径未配置")
	}
	uname := anchorTail(user)
	o, err := u.objects.Get(u.ctx(), schemelib.KindUser, "global", uname)
	if err != nil {
		return fmt.Errorf("usersys: 用户不在册（%s）: %w", uname, err)
	}
	next, nerr := touchLastSeenYAML(o.Content, at)
	if nerr != nil {
		return nerr
	}
	obj := &repository.Object{
		Kind: schemelib.KindUser, Scope: "global", Name: uname,
		ResourceVersion: o.ResourceVersion, Content: next,
	}
	_, err = u.applier.Apply(u.ctx(), obj, apply.Options{FieldManager: "usersys:login"})
	return err
}

// Publish 事件发布（类型注册校验+归档走既有发布面；involved=User/global/<name>）。
// 非权威 best-effort：发布失败只记日志（事件是通知不是账面权威——判定/账面不因发布翻转）。
func (u *userDocStore) Publish(typ, user, dedupKey, level string) {
	if u.pub == nil || u.sch == nil {
		return
	}
	if _, err := u.sch.LookupEventType(typ); err != nil {
		return // 类型未注册=零发布（不发明事件）
	}
	// 引擎内部事实=source 服务侧判定（PublishAs 恒 system——登录/绑定/偏好非人工注入）；
	// 发布权限域不适用（PublishAs 不走 publish×events 判定——机器通路既有口径）。
	// PublisherFace 仅声明 Publish（HTTP 注入面同款）；系统源发布走 PublishAs 可选能力
	// 断言（eventpub.Publisher 满足；缺席=静默跳过——best-effort 语义不变）。
	if pa, ok := u.pub.(interface {
		PublishAs(req eventpub.Request, source string) (*eventbus.Event, error)
	}); ok {
		_, _ = pa.PublishAs(eventpub.Request{
			Type: typ, Involved: schemelib.KindUser + "/global/" + anchorTail(user),
			DedupKey: dedupKey, Level: level,
		}, eventpub.SourceSystem)
	}
}

// ───────────────────────── 路由注册 ─────────────────────────

// registerUsersRoutes 用户系统三面路由注册（login/logout/me + bindings + notify-prefs）。
func registerUsersRoutes(d *deps, mux *http.ServeMux) {
	ledger, store := d.o.usersLedger, d.o.usersStore
	now := func() time.Time { return time.Now() }
	// 会话 cookie 名与属性（HttpOnly+SameSite=Lax；随机 256bit 零凭据成分）。
	getCookie := usersSessionToken
	writeErr := func(w http.ResponseWriter, code int, err error) {
		writeJSON(w, code, map[string]any{"error": err.Error()})
	}
	needFace := func(w http.ResponseWriter) bool {
		if ledger == nil || store == nil {
			writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("用户面未配置（usersys 面缺席——部署未装配 usersys）"))
			return false
		}
		return true
	}

	mux.HandleFunc("POST /v1/users/login", func(w http.ResponseWriter, r *http.Request) {
		if !needFace(w) {
			return
		}
		portal, err := portalOf(r, d.o)
		if err != nil {
			userWorkbenchError(w, http.StatusServiceUnavailable, "用户系统配置暂不可用")
			return
		}
		if portal.Type == schemelib.PortalTypeSso {
			userWorkbenchError(w, http.StatusForbidden, "请使用 SSO 登录")
			return
		}
		root := currentBuiltinRoot(d.sch)
		var req struct {
			User string `json:"user"`
			Cred string `json:"cred"` // 登录凭据（校验即弃——响应/日志/事件零回显零成分）
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("请求体不可解析: %v", err))
			return
		}
		user := req.User
		if user == "" {
			user = "user/global/" + usersys.LoginSubject
		}
		if portal.Type != "" || root.Account != "" {
			name := strings.TrimPrefix(user, "user/global/")
			if !usersys.AccountName.MatchString(name) {
				userWorkbenchError(w, http.StatusBadRequest, "登录名无效")
				return
			}
			user = "user/global/" + name
		}
		var expected usersys.Expectation
		if d.o.usersRefs != nil {
			expected = d.o.usersRefs(user)
		}
		expected = portal.Restrict(expected)
		var sess *usersys.LoginSession
		if root.Account != "" && user == "user/global/"+root.Account {
			password, passwordErr := builtinRootPassword(d.o, root)
			if passwordErr != nil {
				userWorkbenchError(w, http.StatusServiceUnavailable, "内置根账号的密码 Secret 暂不可用")
				return
			}
			sess, err = ledger.LoginBuiltinRoot(store, user, req.Cred, password, builtinRootSource(root), now())
		} else {
			sess, err = ledger.LoginRefs(store, user, req.Cred, now(), expected.Values, expected.ConnectorRefs)
		}
		if err != nil && errorsIs(err, usersys.ErrNoCredentials) && expected.NoCredReason != "" {
			// issue #436 缺口成因透传：主体不在册/声明未入库分立成词（errors.Is 判定
			// 零翻转——下方 env-token 直通与 503 投影口径不变）。
			err = fmt.Errorf("%w: %s", err, expected.NoCredReason)
		}
		cred := req.Cred // #307：原文留副本供 env-token 直通比对（req.Cred 随即清零零残留）
		req.Cred = ""    // 受理即弃（后续路径零凭据残留）
		if err != nil {
			// #307：usersys 未声明凭据（ErrNoCredentials——部署没给 User.auth.tokenRefs）时，
			// 内置 env-token 可作登录凭据直通（与写面鉴权闸同一 token、同一 cookie 通道）——
			// 「token 登录」从此真的被服务端消费（#283 token 会话写权准入的登录半边收口）。
			// token 鉴权关断的部署（authToken 空）不给假登录：原样回 503（前端形态提示免鉴权）。
			if root.Account == "" && (portal.Type == "" || portal.Type == schemelib.PortalTypeBuiltin) && errorsIs(err, usersys.ErrNoCredentials) &&
				d.o.authToken != "" && strings.TrimSpace(cred) == d.o.authToken {
				setCoreTokenCookie(w, d.o.authToken)
				writeJSON(w, http.StatusOK, map[string]any{
					"user": EnvTokenSubject, "loginAt": now().UTC().Format(time.RFC3339),
					"authSource": "env-token",
					"note":       "内置 env-token 直通（usersys 未声明登录凭据——token 会话写权准入同 #283）",
				})
				return
			}
			switch {
			case errorsIs(err, usersys.ErrNoCredentials), errorsIs(err, usersys.ErrSessionUnavailable):
				writeErr(w, http.StatusServiceUnavailable, err)
			case errorsIs(err, usersys.ErrUnauthorized):
				writeErr(w, http.StatusUnauthorized, err)
			default:
				writeErr(w, http.StatusInternalServerError, err)
			}
			return
		}
		setUsersSessionCookie(w, sess)
		writeJSON(w, http.StatusOK, map[string]any{
			"user": sess.User, "loginAt": sess.LoginAt.UTC().Format(time.RFC3339),
			"expiresAt": sess.ExpiresAt.UTC().Format(time.RFC3339),
		})
	})
	mux.HandleFunc("POST /v1/users/logout", func(w http.ResponseWriter, r *http.Request) {
		if ledger == nil {
			writeErr(w, http.StatusServiceUnavailable, fmt.Errorf("用户面未配置（usersys 面缺席）"))
			return
		}
		if err := ledger.Logout(getCookie(r)); err != nil {
			writeErr(w, http.StatusServiceUnavailable, err)
			return
		}
		clearUsersSessionCookie(w)
		writeJSON(w, http.StatusOK, map[string]any{"loggedOut": true})
	})
	mux.HandleFunc("GET /v1/users/me", func(w http.ResponseWriter, r *http.Request) {
		if !needFace(w) {
			return
		}
		sess, ok := ledger.Touch(getCookie(r), now())
		if !ok {
			// #307：usersys 票缺席时认 env-token 会话（cookie/Bearer/?token= 三通道与写闸同源）——
			// token 登录后右上角登录态、审批写面凭据消费链路从此闭合（不再「已登录仍显登录」）。
			if d.o.authToken != "" && tokenAuthenticated(r, d.o.authToken) {
				writeJSON(w, http.StatusOK, envTokenMeAccount())
				return
			}
			writeErr(w, http.StatusUnauthorized, fmt.Errorf("未登录（会话缺席或已过期——重新登录）"))
			return
		}
		account := meAccount(d.o, sess)
		if d.o.ldapRoles != nil {
			account.Roles = append(account.Roles, d.o.ldapRoles(r.Context(), sess)...)
		}
		account.Roles = append(account.Roles, builtinRootRoles(d.sch)(r.Context(), sess)...)
		account.Roles = append(account.Roles, d.directoryGroupRoles(r.Context(), sess)...)
		if strings.HasPrefix(account.AuthSource, usersys.LDAPSessionPrefix) {
			account.AuthSource = "ldap"
		}
		if strings.HasPrefix(account.AuthSource, usersys.SSODirectoryPrefix) {
			account.AuthSource = "authentik"
		}
		if strings.HasPrefix(sess.AuthSource, builtinRootPrefix) {
			account.AuthSource = "builtin-root"
		}
		writeJSON(w, http.StatusOK, account)
	})
	mux.HandleFunc("GET /v1/users/bindings", func(w http.ResponseWriter, _ *http.Request) {
		if !needFace(w) {
			return
		}
		rows, err := store.ListBindings()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		ledger.ReloadBindings(rows) // 文档面权威→投影刷新（读路径即同步，零双源漂移窗）
		writeJSON(w, http.StatusOK, map[string]any{"count": len(rows), "bindings": rows})
	})
	mux.HandleFunc("POST /v1/users/bindings", func(w http.ResponseWriter, r *http.Request) {
		if !needFace(w) {
			return
		}
		if d.applier == nil {
			writeErr(w, http.StatusMethodNotAllowed, fmt.Errorf("绑定写路径未开启（cored 缺 --allow-apply；缺省只读）"))
			return
		}
		sess, ok := ledger.Touch(getCookie(r), now())
		if !ok {
			writeErr(w, http.StatusUnauthorized, fmt.Errorf("未登录——先 POST /v1/users/login"))
			return
		}
		var req struct {
			Kind string `json:"kind"`
			Ref  string `json:"ref"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("请求体不可解析: %v", err))
			return
		}
		b, err := ledger.CreateBinding(store, sess.User, req.Kind, req.Ref, "console:"+sess.User, now())
		if err != nil {
			switch {
			case errorsIs(err, usersys.ErrBindingConflict):
				writeErr(w, http.StatusConflict, err)
			case errorsIs(err, usersys.ErrBadBinding):
				writeErr(w, http.StatusBadRequest, err)
			default:
				writeErr(w, http.StatusInternalServerError, err)
			}
			return
		}
		writeJSON(w, http.StatusOK, b)
	})
	mux.HandleFunc("DELETE /v1/users/bindings/{kind}", func(w http.ResponseWriter, r *http.Request) {
		if !needFace(w) {
			return
		}
		if d.applier == nil {
			writeErr(w, http.StatusMethodNotAllowed, fmt.Errorf("绑定写路径未开启（cored 缺 --allow-apply；缺省只读）"))
			return
		}
		sess, ok := ledger.Touch(getCookie(r), now())
		if !ok {
			writeErr(w, http.StatusUnauthorized, fmt.Errorf("未登录——先 POST /v1/users/login"))
			return
		}
		b, err := ledger.RevokeBinding(store, sess.User, r.PathValue("kind"), now())
		if err != nil {
			if errorsIs(err, usersys.ErrNoUser) {
				writeErr(w, http.StatusNotFound, err)
				return
			}
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, b)
	})
	mux.HandleFunc("GET /v1/users/notify-prefs", func(w http.ResponseWriter, r *http.Request) {
		if !needFace(w) {
			return
		}
		user := r.URL.Query().Get("user")
		if user == "" {
			sess, ok := ledger.Touch(getCookie(r), now())
			if !ok {
				writeErr(w, http.StatusUnauthorized, fmt.Errorf("未登录——先 POST /v1/users/login"))
				return
			}
			user = sess.User
		}
		p, ok, err := store.GetPrefs(user)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		if !ok {
			writeJSON(w, http.StatusOK, map[string]any{
				"configured": false,
				"note":       "偏好未配置",
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"configured": true, "prefs": p})
	})
	mux.HandleFunc("PUT /v1/users/notify-prefs", func(w http.ResponseWriter, r *http.Request) {
		if !needFace(w) {
			return
		}
		if d.applier == nil {
			writeErr(w, http.StatusMethodNotAllowed, fmt.Errorf("偏好写路径未开启（cored 缺 --allow-apply；缺省只读）"))
			return
		}
		sess, ok := ledger.Touch(getCookie(r), now())
		if !ok {
			writeErr(w, http.StatusUnauthorized, fmt.Errorf("未登录——先 POST /v1/users/login"))
			return
		}
		var req struct {
			Channels  []usersys.PrefsChannelRow `json:"channels"`
			MinLevel  string                    `json:"minLevel"`
			QuietFrom string                    `json:"quietFrom"`
			QuietTo   string                    `json:"quietTo"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("请求体不可解析: %v", err))
			return
		}
		p, err := ledger.SetPrefs(store, sess.User, usersys.Prefs{
			Channels: req.Channels, MinLevel: req.MinLevel,
			QuietFrom: req.QuietFrom, QuietTo: req.QuietTo,
		}, now())
		if err != nil {
			if errorsIs(err, usersys.ErrBadPrefs) {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, p)
	})
}

// ───────────────────────── helpers ─────────────────────────

// usersSessionCookie 会话 cookie 名（登录/SSO/主体中间件同源单点）。
const usersSessionCookie = "cc-users-session"

// usersSessionToken 请求会话票（缺席=空串）。
func usersSessionToken(r *http.Request) string {
	c, err := r.Cookie(usersSessionCookie)
	if err != nil {
		return ""
	}
	return c.Value
}

// setUsersSessionCookie 落会话票（HttpOnly+SameSite=Lax；过期随会话账）。
func setUsersSessionCookie(w http.ResponseWriter, sess *usersys.LoginSession) {
	http.SetCookie(w, &http.Cookie{
		Name: usersSessionCookie, Value: sess.Token, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Expires: sess.ExpiresAt,
	})
}

// clearUsersSessionCookie 清会话票（注销；幂等）。
func clearUsersSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: usersSessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
}

// meAccount 主体投影（会话账是登录态权威；usersMe 注入=文档面补充 display/roles/groups——
// 文档面缺席（SSO 用户未建 User 对象）时保留会话主体）。
func meAccount(o *options, sess *usersys.LoginSession) usersys.Account {
	acct := usersys.Account{
		User: sess.User, Display: sess.Display, Roles: append([]string{}, sess.Roles...),
		Groups: append([]string{}, sess.Groups...), AuthSource: sess.AuthSource,
		LastSeen: sess.LoginAt.UTC().Format(time.RFC3339),
	}
	if o.usersMe != nil {
		if a := o.usersMe(sess.User); a != nil {
			if a.User != "" {
				acct.User = a.User
			}
			if a.Display != "" {
				acct.Display = a.Display
			}
			if len(a.Roles) > 0 {
				acct.Roles = a.Roles
			}
			if len(a.Groups) > 0 {
				acct.Groups = a.Groups
			}
			if a.AuthSource != "" {
				acct.AuthSource = a.AuthSource
			}
		}
	}
	return acct
}

// EnvTokenSubject env-token 会话的合成主体名（#307——token 会话在 users/me 可见可显）。
const EnvTokenSubject = "user/global/env-token"

// envTokenMeAccount env-token 会话主体投影（token 在账=全权会话——写闸三通道同源形态）。
// token 本身不携带角色账——global/admin 与写面准入形态一致（middleware_auth 过闸即可写）。
func envTokenMeAccount() usersys.Account {
	return usersys.Account{
		User:       EnvTokenSubject,
		Display:    "内置 token 会话",
		Roles:      []string{"global/admin"},
		AuthSource: "env-token",
		LastSeen:   time.Now().UTC().Format(time.RFC3339),
	}
}

func anchorTail(anchor string) string {
	parts := strings.Split(anchor, "/")
	return parts[len(parts)-1]
}

func prefsObjName(user string) string {
	return "np-" + anchorTail(user)
}

// parseBindingDoc UserBinding 对象原文 → 投影行（声明面形态）。
func parseBindingDoc(raw []byte) (usersys.Binding, error) {
	var doc struct {
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
		Spec   schemelib.UserBindingSpec
		Status schemelib.UserBindingStatus
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return usersys.Binding{}, err
	}
	return usersys.Binding{
		Name: doc.Metadata.Name, User: doc.Spec.User, Kind: string(doc.Spec.Kind),
		Ref: doc.Spec.Ref, BoundBy: doc.Spec.BoundBy,
		Active:  doc.Status.Active == nil || *doc.Status.Active,
		BoundAt: doc.Status.BoundAt,
	}, nil
}

// parsePrefsDoc NotificationPreference 对象原文 → 投影。
func parsePrefsDoc(raw []byte) (usersys.Prefs, error) {
	var doc struct {
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
		Spec   schemelib.NotificationPreferenceSpec
		Status schemelib.NotificationPreferenceStatus
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return usersys.Prefs{}, err
	}
	p := usersys.Prefs{
		Name: doc.Metadata.Name, User: doc.Spec.User, MinLevel: string(doc.Spec.MinLevel),

		UpdatedAt: doc.Status.UpdatedAt,
	}
	if q := doc.Spec.QuietHours; q != nil {
		p.QuietFrom, p.QuietTo = q.From, q.To
	}
	for _, c := range doc.Spec.Channels {
		p.Channels = append(p.Channels, usersys.PrefsChannelRow{Kind: string(c.Kind), Route: c.Route})
	}
	return p, nil
}

// touchLastSeenYAML User 对象原文 status.lastSeen 回写（保原文其余字节；status 缺席=补块）。
func touchLastSeenYAML(raw []byte, at time.Time) ([]byte, error) {
	text := string(raw)
	stamp := at.UTC().Format(time.RFC3339)
	if i := strings.Index(text, "status:"); i >= 0 {
		if j := strings.Index(text[i:], "lastSeen:"); j >= 0 {
			lineStart := i + j
			lineEnd := lineStart + len("lastSeen:")
			for lineEnd < len(text) && text[lineEnd] != '\n' {
				lineEnd++
			}
			return []byte(text[:lineStart] + "lastSeen: " + stamp + text[lineEnd:]), nil
		}
		// status: 在但无 lastSeen → 块内补行。
		insert := i + len("status:")
		return []byte(text[:insert] + "\n  lastSeen: " + stamp + text[insert:]), nil
	}
	return append([]byte(text), []byte("status:\n  lastSeen: "+stamp+"\n")...), nil
}

// errorsIs 哨兵等值判（含 wrap 错误文本前缀兜底——repository 哨兵经 %w 包裹）。
func errorsIs(err error, target error) bool {
	if err == nil || target == nil {
		return false
	}
	for e := err; e != nil; e = unwrapErr(e) {
		if e == target {
			return true
		}
	}
	return false
}

func unwrapErr(err error) error {
	type unwrapper interface{ Unwrap() error }
	if u, ok := err.(unwrapper); ok {
		return u.Unwrap()
	}
	return nil
}

// errorsIsNotFound 对象缺席哨兵（repository.ErrNotFound 族）。
func errorsIsNotFound(err error) bool {
	return errorsIs(err, repository.ErrNotFound)
}

func (u *userDocStore) currentRV(kind, scope, name string) int64 {
	if u.objects == nil {
		return 0
	}
	o, err := u.objects.Get(u.ctx(), kind, scope, name)
	if err != nil || o == nil {
		return 0 // 创建（rv=0）；读失败=乐观锁不设防（apply 引擎同轮冲突兜底）
	}
	return o.ResourceVersion
}

// compile 期口面校验（userDocStore 满足 UsersStore）。
var _ UsersStore = (*userDocStore)(nil)

// permission 占位引用（permission.Subject 经 usersys.Login 会话签名不参与本面判定；
// 保留导入语义锚——会话面零旁路权限系统）。
var _ = permission.Subject{}
