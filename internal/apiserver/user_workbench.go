package apiserver

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

func WithUserPortal(read func(context.Context) (usersys.Portal, error),
	changePassword func(context.Context, string, string, string, string) error) Option {
	return func(o *options) {
		o.userPortal = read
		o.userPasswordChange = changePassword
	}
}

func WithUserDirectory(read func(context.Context, string, string, string) ([]byte, error)) Option {
	return func(o *options) { o.userDirectory = read }
}

func WithLDAPAdmin(roles func(context.Context, *usersys.LoginSession) []string,
	groupOK func(context.Context, scheme.UserSystemLDAP, string) bool) Option {
	return func(o *options) {
		o.ldapRoles, o.ldapAdminGroupOK = roles, groupOK
	}
}

func portalOf(r *http.Request, o *options) (usersys.Portal, error) {
	if o.userPortal == nil {
		return usersys.Portal{}, nil
	}
	return o.userPortal(r.Context())
}

func portalAllowsSSO(r *http.Request, o *options) bool {
	p, err := portalOf(r, o)
	return err == nil && (p.Type == "" || p.Type == schemelib.PortalTypeSso)
}

func userWorkbenchError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func registerUserWorkbench(d *deps, mux *http.ServeMux) {
	o := d.o
	registerDirectorySync(d, mux)
	d.registerGroupSync(mux)
	mux.HandleFunc("GET /v1/user-system/directory", d.userDirectoryView)
	mux.HandleFunc("GET /v1/user-system/directory/{kind}/{name}", func(w http.ResponseWriter, r *http.Request) {
		if !canManageUsers(o, r) {
			userWorkbenchError(w, http.StatusForbidden, "需要用户管理权限")
			return
		}
		var op string
		switch r.PathValue("kind") {
		case "users":
			op = "user-get"
		case "groups":
			op = "group-get"
		default:
			userWorkbenchError(w, http.StatusNotFound, "目录类型无效")
			return
		}
		name := r.PathValue("name")
		if !usersys.AccountName.MatchString(name) {
			userWorkbenchError(w, http.StatusBadRequest, "目录名称无效")
			return
		}
		portal, err := portalOf(r, o)
		if err != nil || portal.Type != schemelib.PortalTypeLdap || o.userDirectory == nil {
			userWorkbenchError(w, http.StatusServiceUnavailable, "LDAP 目录未接入")
			return
		}
		data, err := o.userDirectory(r.Context(), portal.Connector, op, name)
		if err != nil || !json.Valid(data) {
			userWorkbenchError(w, http.StatusBadGateway, "LDAP 目录查询失败")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, json.RawMessage(data))
	})
	mux.HandleFunc("GET /v1/user-system", func(w http.ResponseWriter, r *http.Request) {
		p, err := portalOf(r, o)
		if err != nil {
			userWorkbenchError(w, http.StatusServiceUnavailable, "用户系统配置暂不可用")
			return
		}
		canConfigure := d.applier != nil && canManageUsers(o, r)
		choices := userConnectorOptions(r.Context(), d.objects)
		for name, ops := range choices {
			choices[name] = supportedUserConnectorOps(name, ops)
		}
		selectedDirectory := p.DirectoryConnector
		if p.Directory == "feishu" && selectedDirectory == "" {
			selectedDirectory = "connectops-feishu"
		}
		ldapOps := []string{}
		if p.Type == schemelib.PortalTypeLdap && o.userDirectory != nil {
			ldapOps = choices[p.Connector]
		}
		out := map[string]any{
			"portal": p, "canConfigure": canConfigure, "ldapOps": ldapOps,
			"directoryConnector": selectedDirectory, "directoryOps": choices[selectedDirectory],
			"canCallDirectory": selectedDirectory != "" && o.perm != nil &&
				o.perm.Check(*subjectFrom(r, nil), "ops/"+selectedDirectory, "call", permission.ByRole) == nil,
		}
		if canConfigure && d.objects != nil {
			out["connectors"] = choices
			out["installers"] = userInstallers(r.Context(), d.objects)
			settings, _ := d.sch.UserSystem()
			out["ldapAdminGroup"] = settings.LDAP.AdminGroup
			out["ldapGroupSync"] = p.Type == schemelib.PortalTypeLdap && o.userDirectory != nil
			out["ssoGroupSync"] = settings.SSOGroupTokenRef != "" && o.authn != nil && o.authnCfg != nil
			out["builtinRoot"] = settings.BuiltinRoot
		}
		writeJSON(w, http.StatusOK, out)
	})

	mux.HandleFunc("PUT /v1/user-system", func(w http.ResponseWriter, r *http.Request) {
		if d.applier == nil || d.objects == nil {
			userWorkbenchError(w, http.StatusMethodNotAllowed, "用户系统配置为只读")
			return
		}
		if !canManageUsers(o, r) {
			userWorkbenchError(w, http.StatusForbidden, "需要用户管理权限")
			return
		}
		var req struct {
			usersys.Portal
			Admin           string `json:"admin"`
			LDAPAdminGroup  string `json:"ldapAdminGroup"`
			RootPassword    string `json:"rootPassword"`
			RootPasswordRef string `json:"rootPasswordRef"`
			DesignAck       bool   `json:"designAck"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
			userWorkbenchError(w, http.StatusBadRequest, "用户系统配置格式无效")
			return
		}
		obj, err := rootSchemeForUserPortal(r.Context(), d)
		if err != nil {
			writeObjErr(w, err)
			return
		}
		rootScheme, err := scheme.Load(obj.Content)
		if err != nil {
			userWorkbenchError(w, http.StatusConflict, "根 Scheme 未通过校验")
			return
		}
		currentSettings, _ := rootScheme.UserSystem()
		current := usersys.Portal(currentSettings.Portal)
		adminGroup := ""
		var builtinRoot *scheme.UserSystemBuiltinRoot
		var newPasswordSecret string
		if req.Action == "attach" && req.Type == "feishu" {
			connector := req.Connector
			if connector == "" {
				connector = current.DirectoryConnector
				if connector == "" {
					connector = "connectops-feishu"
				}
			}
			if !usersys.AccountName.MatchString(connector) || !hasDirectoryConnectorOp(r.Context(), d.objects, connector) {
				userWorkbenchError(w, http.StatusConflict, "请选择已登记飞书通讯录读取能力的 ConnectOps")
				return
			}
			req.Portal = current
			req.Directory, req.DirectoryConnector = "feishu", connector
		} else {
			req.Directory, req.DirectoryConnector = current.Directory, current.DirectoryConnector
			if err := req.Portal.Validate(); err != nil {
				userWorkbenchError(w, http.StatusBadRequest, err.Error())
				return
			}
			if req.Connector != "" && !hasConnectorOp(r.Context(), d.objects, req.Connector, "user-auth") {
				userWorkbenchError(w, http.StatusConflict, "认证连接器未唯一登记 user-auth")
				return
			}
			if req.Type == schemelib.PortalTypeLdap {
				adminGroup = strings.TrimSpace(req.LDAPAdminGroup)
				if !usersys.AccountName.MatchString(adminGroup) {
					userWorkbenchError(w, http.StatusBadRequest, "请填写绑定 global/admin 的 LDAP 组")
					return
				}
				if o.ldapAdminGroupOK == nil || !o.ldapAdminGroupOK(r.Context(), currentSettings.LDAP, adminGroup) {
					userWorkbenchError(w, http.StatusConflict, "无法确认 LDAP 管理员组唯一存在")
					return
				}
			}
			if req.Type == schemelib.PortalTypeBuiltin {
				var prepareErr error
				builtinRoot, newPasswordSecret, prepareErr = prepareBuiltinRoot(o, currentSettings.BuiltinRoot,
					strings.TrimSpace(req.Admin), req.RootPassword, strings.TrimSpace(req.RootPasswordRef))
				if prepareErr != nil {
					userWorkbenchError(w, http.StatusBadRequest, prepareErr.Error())
					return
				}
			} else if !portalAdminReady(d, req.Portal, req.Admin) {
				userWorkbenchError(w, http.StatusConflict, "请先配置一个能通过所选方式登录的 cored 管理员")
				return
			}
		}
		obj.Content, err = updateUserPortalScheme(obj.Content, req.Portal, adminGroup, builtinRoot)
		if err != nil {
			userWorkbenchError(w, http.StatusConflict, err.Error())
			return
		}
		opt := apply.Options{
			FieldManager: "console:user-system", Subject: subjectFrom(r, nil), DesignAck: req.DesignAck,
		}
		if newPasswordSecret != "" {
			preflight := opt
			preflight.DryRun = true
			if _, err := d.applier.Apply(r.Context(), obj, preflight); err != nil {
				writeApplyErr(w, err)
				return
			}
			if err := o.secrets.Set(newPasswordSecret, req.RootPassword); err != nil {
				userWorkbenchError(w, http.StatusServiceUnavailable, "无法保存根账号密码 Secret")
				return
			}
		}
		result, err := d.applier.Apply(r.Context(), obj, opt)
		if err != nil {
			if newPasswordSecret != "" {
				discardUnusedBuiltinRootSecret(d, obj, newPasswordSecret)
			}
			writeApplyErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"portal": req.Portal, "ldapAdminGroup": adminGroup,
			"builtinRoot": builtinRoot, "rv": result.RV})
	})

	mux.HandleFunc("GET /v1/user-system/credentials", d.userCredentialCapabilities)
	mux.HandleFunc("POST /v1/users/password", func(w http.ResponseWriter, r *http.Request) {
		sess, ok := browserUser(o, r)
		if !ok {
			userWorkbenchError(w, http.StatusUnauthorized, "请先登录")
			return
		}
		var req struct{ Current, New string }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil ||
			req.Current == "" || req.New == "" || req.Current == req.New {
			userWorkbenchError(w, http.StatusBadRequest, "请输入当前密码和不同的新密码")
			return
		}
		p, err := portalOf(r, o)
		if err != nil || p.Type != schemelib.PortalTypeLdap || o.userPasswordChange == nil || o.usersRefs == nil {
			userWorkbenchError(w, http.StatusConflict, "当前登录来源未启用直接改密")
			return
		}
		expected := p.Restrict(o.usersRefs(sess.User))
		if len(expected.ConnectorRefs) != 1 {
			userWorkbenchError(w, http.StatusConflict, "该用户的 LDAP 身份未唯一绑定")
			return
		}
		if err := o.userPasswordChange(r.Context(), p.Connector, accountName(sess.User), req.Current, req.New); err != nil {
			userWorkbenchError(w, http.StatusBadGateway, "LDAP 改密失败")
			return
		}
		revoked := o.usersLedger.RevokeUserSessions(sess.User) == nil
		auditCredentialChange(o, sess.User, "password")
		clearUsersSessionCookie(w)
		writeJSON(w, http.StatusOK, map[string]bool{"changed": true, "sessionsRevoked": revoked})
	})

	mux.HandleFunc("POST /v1/users/token-rotate", func(w http.ResponseWriter, r *http.Request) {
		rotateUserToken(d, w, r)
	})
}

func rootSchemeForUserPortal(ctx context.Context, d *deps) (*repository.Object, error) {
	scope, name := d.sch.RootObjectKey()
	obj, err := d.objects.Get(ctx, schemelib.KindScheme, scope, name)
	if err == nil {
		copy := *obj
		return &copy, nil
	}
	if !errors.Is(err, repository.ErrNotFound) {
		return nil, err
	}
	var raw []byte
	if d.sch.Source != "" {
		raw, err = os.ReadFile(d.sch.Source)
	} else {
		raw, err = d.sch.RootYAML()
	}
	if err != nil {
		return nil, err
	}
	return &repository.Object{Kind: schemelib.KindScheme, Scope: scope, Name: name, Content: raw}, nil
}

func updateUserPortalScheme(content []byte, portal usersys.Portal, adminGroup string, builtinRoot *scheme.UserSystemBuiltinRoot) ([]byte, error) {
	var doc, encoded yaml.Node
	if err := yaml.Unmarshal(content, &doc); err != nil || len(doc.Content) != 1 {
		return nil, fmt.Errorf("根 Scheme 无法解析")
	}
	spec, err := tunableEnsureMapping(doc.Content[0], "spec")
	if err != nil {
		return nil, err
	}
	runtime, err := tunableEnsureMapping(spec, schemelib.SchemeFieldRuntime)
	if err != nil {
		return nil, err
	}
	if old := tunableMappingChild(runtime, "userSystem"); old != nil && old.Kind == yaml.ScalarNode && old.Value == "builtin" {
		tunableSetMappingValue(runtime, "userSystem", &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"})
	}
	system, err := tunableEnsureMapping(runtime, "userSystem")
	if err != nil {
		return nil, err
	}
	if err := encoded.Encode(portal); err != nil {
		return nil, err
	}
	if !tunableSetMappingValue(system, "portal", &encoded) {
		system.Content = append(system.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "portal"}, &encoded)
	}
	if adminGroup != "" {
		ldap, err := tunableEnsureMapping(system, "ldap")
		if err != nil {
			return nil, err
		}
		value := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: adminGroup}
		if !tunableSetMappingValue(ldap, "adminGroup", value) {
			ldap.Content = append(ldap.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "adminGroup"}, value)
		}
	}
	if builtinRoot != nil {
		var value yaml.Node
		if err := value.Encode(builtinRoot); err != nil {
			return nil, err
		}
		if !tunableSetMappingValue(system, "builtinRoot", &value) {
			system.Content = append(system.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "builtinRoot"}, &value)
		}
	}
	raw, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, err
	}
	if _, err := scheme.Load(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func hasConnectorOp(ctx context.Context, src ObjectSource, name, operation string) bool {
	for _, op := range userConnectorOptions(ctx, src)[name] {
		if op == operation {
			return true
		}
	}
	return false
}

// The generic ConnectOps endpoint requires an operation to be present on the runtime driver.
func supportedUserConnectorOps(name string, declared []string) []string {
	driver, registered := connectors.LookupOpsConnector(name)
	var out []string
	for _, op := range declared {
		if !strings.HasPrefix(op, "directory-") || registered && connectors.HasOp(driver, op) {
			out = append(out, op)
		}
	}
	return out
}

func hasDirectoryConnectorOp(ctx context.Context, src ObjectSource, name string) bool {
	for _, op := range supportedUserConnectorOps(name, userConnectorOptions(ctx, src)[name]) {
		if op == "directory-user-get" {
			return true
		}
	}
	return false
}

func userConnectorOptions(ctx context.Context, src ObjectSource) map[string][]string {
	options := make(map[string][]string)
	if src == nil {
		return options
	}
	rows, err := src.List(ctx, schemelib.KindConnectorOps, "")
	if err != nil {
		return options
	}
	names := make(map[string]int)
	for _, row := range rows {
		if row == nil || !usersys.AccountName.MatchString(row.Name) {
			continue
		}
		names[row.Name]++
		if names[row.Name] > 1 {
			delete(options, row.Name)
			continue
		}
		var doc struct{ Spec struct{ Ops []string } }
		if yaml.Unmarshal(row.Content, &doc) != nil {
			continue
		}
		for _, op := range doc.Spec.Ops {
			if op == "user-auth" || op == "user-get" || op == "group-get" || op == "group-search" || op == "user-search" || strings.HasPrefix(op, "directory-") {
				options[row.Name] = append(options[row.Name], op)
			}
		}
		sort.Strings(options[row.Name])
	}
	return options
}

func userInstallers(ctx context.Context, src ObjectSource) map[string]string {
	found := make(map[string]string)
	for _, kind := range []string{"ldap", "sso"} {
		tmpl, err := src.Get(ctx, schemelib.KindTemplate, "global", "user-system-create-"+kind)
		if err != nil {
			continue
		}
		var spec struct {
			Spec struct {
				Mold struct {
					InstallWorkflow string `yaml:"installWorkflow"`
				}
			}
		}
		if yaml.Unmarshal(tmpl.Content, &spec) != nil {
			continue
		}
		name := spec.Spec.Mold.InstallWorkflow
		if usersys.AccountName.MatchString(name) {
			if _, err := src.Get(ctx, schemelib.KindWorkflow, "user", name); err == nil {
				found[kind] = name
			}
		}
	}
	return found
}

func accountName(subject string) string {
	return subject[strings.LastIndexByte(subject, '/')+1:]
}

func browserUser(o *options, r *http.Request) (*usersys.LoginSession, bool) {
	if o.usersLedger == nil {
		return nil, false
	}
	return o.usersLedger.Touch(usersSessionToken(r), time.Now())
}

func canManageUsers(o *options, r *http.Request) bool {
	return o.perm != nil && o.perm.Check(*subjectFrom(r, nil), "global", "write", permission.ByRole) == nil
}

func portalAdminReady(d *deps, p usersys.Portal, admin string) bool {
	o := d.o
	if p.Type == schemelib.PortalTypeSso {
		if o.authnCfg == nil {
			return false
		}
		cfg, err := o.authnCfg()
		return err == nil && cfg != nil && cfg.Validate() == nil
	}
	if !usersys.AccountName.MatchString(admin) || o.usersMe == nil || o.usersRefs == nil || o.perm == nil {
		return false
	}
	subject := "user/global/" + admin
	account := o.usersMe(subject)
	if account == nil || o.perm.Check(permission.Subject{User: subject, Roles: account.Roles, Groups: account.Groups}, "global", "write", permission.ByRole) != nil {
		return false
	}
	expected := p.Restrict(o.usersRefs(subject))
	if p.Connector != "" {
		return len(expected.ConnectorRefs) > 0
	}
	for _, refs := range expected.Values {
		for _, ref := range refs {
			if ref != "" {
				return true
			}
		}
	}
	return false
}

func rotateUserToken(d *deps, w http.ResponseWriter, r *http.Request) {
	o := d.o
	if d.applier == nil || d.objects == nil || o.secrets == nil {
		userWorkbenchError(w, http.StatusServiceUnavailable, "用户凭据服务暂不可用")
		return
	}
	var req struct{ User string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		userWorkbenchError(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	sess, loggedIn := browserUser(o, r)
	if req.User == "" && loggedIn {
		req.User = accountName(sess.User)
	}
	self := loggedIn && req.User == accountName(sess.User)
	if !self && !(authenticatedSubject(r) && canManageUsers(o, r)) {
		userWorkbenchError(w, http.StatusForbidden, "只能重置本人或已授权管理的用户 token")
		return
	}
	if !usersys.AccountName.MatchString(req.User) {
		userWorkbenchError(w, http.StatusBadRequest, "用户名无效")
		return
	}
	key, err := d.managedTokenKey(r.Context(), req.User)
	if err != nil {
		writeObjErr(w, err)
		return
	}
	if key == "" {
		userWorkbenchError(w, http.StatusConflict, "该用户的 token 由其他来源管理")
		return
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		userWorkbenchError(w, http.StatusInternalServerError, "无法生成 token")
		return
	}
	token := base64.RawURLEncoding.EncodeToString(buf)
	if err := o.secrets.Set(key, token); err != nil {
		userWorkbenchError(w, http.StatusServiceUnavailable, "无法保存新 token")
		return
	}
	revoked := o.usersLedger != nil && o.usersLedger.RevokeUserSessions("user/global/"+req.User) == nil
	auditCredentialChange(o, "user/global/"+req.User, "token")
	if self {
		_ = o.usersLedger.Logout(usersSessionToken(r))
		clearUsersSessionCookie(w)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "sessionsRevoked": revoked})
}

func (d *deps) managedTokenKey(ctx context.Context, user string) (string, error) {
	obj, err := d.objects.Get(ctx, schemelib.KindUser, "global", user)
	if err != nil {
		return "", err
	}
	var doc struct {
		Spec struct {
			Auth struct {
				Mode      string
				TokenRefs []string `yaml:"tokenRefs"`
			}
		}
	}
	key := "user-system/token/" + user
	auth := &doc.Spec.Auth
	if err := yaml.Unmarshal(obj.Content, &doc); err != nil || auth.Mode != schemelib.UserSpecAuthModeToken ||
		len(auth.TokenRefs) != 1 || auth.TokenRefs[0] != "secret:"+key {
		return "", nil
	}
	return key, nil
}

func (d *deps) userCredentialCapabilities(w http.ResponseWriter, r *http.Request) {
	o := d.o
	sess, loggedIn := browserUser(o, r)
	current := ""
	if loggedIn {
		current = accountName(sess.User)
	}
	target := r.URL.Query().Get("user")
	if target == "" {
		target = current
	}
	manage := authenticatedSubject(r) && canManageUsers(o, r)
	if target != current && !manage {
		userWorkbenchError(w, http.StatusForbidden, "只能管理本人凭据")
		return
	}
	if target != "" && !usersys.AccountName.MatchString(target) {
		userWorkbenchError(w, http.StatusBadRequest, "用户名无效")
		return
	}
	portal, err := portalOf(r, o)
	password := loggedIn && err == nil && portal.Type == schemelib.PortalTypeLdap && o.userPasswordChange != nil &&
		o.usersRefs != nil && len(portal.Restrict(o.usersRefs(sess.User)).ConnectorRefs) == 1
	token := false
	if target != "" && d.objects != nil && d.applier != nil && o.secrets != nil {
		key, err := d.managedTokenKey(r.Context(), target)
		if err != nil && (target != current || !errors.Is(err, repository.ErrNotFound)) {
			writeObjErr(w, err)
			return
		}
		token = key != ""
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"account": current, "target": target, "canManageOthers": manage,
		"canChangePassword": password, "canRotateToken": token,
	})
}

func auditCredentialChange(o *options, user, kind string) {
	if o.usersStore != nil {
		o.usersStore.Publish(schemelib.EventTypeUserCredentialChanged, user,
			fmt.Sprintf("credential-change:%s:%s:%d", user, kind, time.Now().UnixNano()), "info")
	}
}
