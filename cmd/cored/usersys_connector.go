// User.auth.tokenRefs connector references verify login credentials using the
// CLI connector or the independent HTTP user-directory gateway.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/objectmanager"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// connectorAuthBridge usersys.ConnectorAuthFace 实现（cored 装配侧注入 usersys.New）。
type connectorAuthBridge struct {
	repo    connectorOpsSource
	secrets secretResolver // secret: 形态解析面（nil=env 声明含 secret: 引用时显式报错不外呼）
	managed *objectmanager.Manager
	scheme  *scheme.Scheme
	cache   usersys.DirectoryCache
}

var directoryHTTPClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}}

// secretResolver 部署侧秘密库解析面（*secretstore.Store 同形——避免叶子包依赖方向反转）。
type secretResolver interface {
	Resolve(source string) (string, error)
}

// connectorOpsSource ConnectorOps 声明读面（repository.Repository / 文档库读半边同形）。
type connectorOpsSource interface {
	Get(ctx context.Context, kind, scope, name string) (*repository.Object, error)
	List(ctx context.Context, kind, scope string) ([]*repository.Object, error)
}

// newConnectorAuthBridge 装配（repo 缺席=nil face——connector: 形态一律不命中，fail-closed）。
func newConnectorAuthBridge(repo connectorOpsSource, secrets secretResolver) *connectorAuthBridge {
	if repo == nil {
		return nil
	}
	return &connectorAuthBridge{repo: repo, secrets: secrets}
}

// connectorAuthTimeout 单次 connector 实时认证上限（LDAP bind 常规秒级；超时=显式失败不重试——
// 重试只会重放凭据）。
const connectorAuthTimeout = 15 * time.Second

type connectorAuthConfig struct {
	machineRevision int64
	ref             string
	revision        int64
	cli             *connectors.CLIChannel
	Spec            schemelib.ConnectorBindingSpec
	settings        schemelib.ConnectorRuntime
}

// String settings fall back on blank or non-string values. Environment entries
// merge individually, so an explicitly invalid reference still fails resolution.
func connectorRuntime(doc schemelib.ConnectorBinding) schemelib.ConnectorRuntime {
	return schemelib.ReadConnectorRuntime(func(key string) any {
		if key == schemelib.ConnectorRuntimeFieldEnv {
			env := map[string]any{}
			for _, cfg := range []map[string]any{doc.Config, doc.Spec.Config} {
				entries, _ := cfg[key].(map[string]any)
				for k, v := range entries {
					env[k] = v
				}
			}
			return env
		}
		for _, cfg := range []map[string]any{doc.Spec.Config, doc.Config} {
			if value, ok := cfg[key].(string); ok && strings.TrimSpace(value) != "" {
				return strings.TrimSpace(value)
			}
		}
		return nil
	})
}

func (b *connectorAuthBridge) config(ctx context.Context, name string) (connectorAuthConfig, error) {
	var config connectorAuthConfig
	if b.managed != nil {
		value, err := b.managed.Get(ctx, objectmanager.Key{Kind: schemelib.KindConnectorOps, Name: name})
		if err != nil {
			return config, err
		}
		return value.(connectorAuthConfig), nil
	}
	objs, err := b.repo.List(ctx, schemelib.KindConnectorOps, "")
	if err != nil {
		return config, fmt.Errorf("读取 ConnectorOps 声明失败: %w", err)
	}
	found := false
	for _, obj := range objs {
		if obj == nil || obj.Name != name {
			continue
		}
		if found {
			return config, fmt.Errorf("ConnectorOps %s 在多个作用域中同名", name)
		}
		config, err = parseConnectorAuthConfig(obj)
		if err != nil {
			return config, err
		}
		found = true
	}
	return config, nil
}

func parseConnectorAuthConfig(obj *repository.Object) (connectorAuthConfig, error) {
	config := connectorAuthConfig{ref: schemelib.KindConnectorOps + "/" + obj.Scope + "/" + obj.Name, revision: obj.ResourceVersion}
	var doc schemelib.ConnectorBinding
	if err := yaml.Unmarshal(obj.Content, &doc); err != nil {
		return config, fmt.Errorf("ConnectorOps %s 声明不可解析", obj.Name)
	}
	config.Spec = doc.Spec
	config.settings = connectorRuntime(doc)
	if binary := config.settings.Binary; binary != "" {
		config.cli = &connectors.CLIChannel{Binary: binary}
	}
	return config, nil
}

func (b *connectorAuthBridge) Auth(ctx context.Context, connector, op, user, password string) error {
	_, err := b.AuthSource(ctx, connector, op, user, password)
	return err
}

func (b *connectorAuthBridge) AuthSource(ctx context.Context, connector, op, user, password string) (string, error) {
	if b == nil || b.repo == nil {
		return "", fmt.Errorf("connector 认证桥未装配")
	}
	ctx, cancel := context.WithTimeout(ctx, connectorAuthTimeout)
	defer cancel()
	settings, _, active := b.ldapScheme(connector)
	if !active {
		return "", b.authConnector(ctx, connector, op, user, password)
	}
	payload := map[string]any{"uid": user, "password": password}
	identity, err := b.directoryIdentity(ctx, user)
	if err != nil || (identity != nil && identity.Connector != connector) {
		log.Print("LDAP user-auth denied reason=invalid_binding")
		return "", fmt.Errorf("LDAP 用户目录绑定无效")
	}
	if identity != nil {
		payload["expectedEntryUUID"] = identity.EntryUUID
	}
	data, err := b.invokeLDAP(ctx, settings.LDAP, "user-auth", payload)
	if reason := ldapAuthFailure(data, err, identity); reason != "" {
		// Never log payloads, connector error text, submitted names or directory IDs.
		log.Printf("LDAP user-auth denied reason=%s", reason)
		return "", fmt.Errorf("LDAP 认证未通过")
	}
	current, _, active := b.ldapScheme(connector)
	source := usersys.LDAPDirectorySource(settings)
	if !active || usersys.LDAPDirectorySource(current) != source {
		return "", fmt.Errorf("LDAP 目录已切换，请重新登录")
	}
	if op != "user-auth" {
		return "", nil
	}
	if identity != nil {
		source += "/" + identity.EntryUUID
	}
	return source, nil
}

// ldapAuthFailure limits operational diagnostics to fixed codes from trusted
// connector versions. The login API returns the same denial for every code.
func ldapAuthFailure(data []byte, err error, identity *usersys.DirectoryIdentity) string {
	if err != nil {
		return "connector_error"
	}
	var reply struct {
		Authenticated bool
		EntryUUID     string
		Failure       string
	}
	if json.Unmarshal(data, &reply) != nil {
		return "invalid_response"
	}
	if !reply.Authenticated || reply.Failure != "" {
		switch reply.Failure {
		case "invalid_credentials", "insufficient_access", "entry_not_found", "timeout",
			"directory_error", "entry_unreadable", "identity_unreadable", "identity_mismatch":
			return reply.Failure
		default:
			return "authentication_denied"
		}
	}
	if identity != nil {
		id := usersys.NormalizeDirectoryID(reply.EntryUUID)
		if id == "" {
			return "identity_unreadable"
		}
		if id != identity.EntryUUID {
			return "identity_mismatch"
		}
	}
	return ""
}

func (b *connectorAuthBridge) authConnector(ctx context.Context, connector, op, user, password string) error {
	if connector == "connectops-ldap" {
		return fmt.Errorf("LDAP 门户须由根 Scheme 声明")
	}
	config, err := b.config(ctx, connector)
	if err != nil {
		return err
	}
	var result []byte
	mode := config.settings.Mode
	switch mode {
	case "http":
		if op != "user-auth" {
			return fmt.Errorf("用户目录 HTTP 认证只支持 user-auth")
		}
		payload, _ := json.Marshal(map[string]string{"uid": user, "password": password})
		result, err = b.callDirectory(ctx, config, "user-auth", payload)
	case "", "cli":
		if config.cli == nil {
			return fmt.Errorf("connector %s 的 cli 通道 binary 未声明", connector)
		}
		env, envErr := b.resolveEnv(config)
		if envErr != nil {
			return envErr
		}
		payload, _ := json.Marshal(map[string]string{"user": user, "uid": user, "password": password})
		result, err = config.cli.InvokeWithEnv(ctx, op, payload, env)
	default:
		return fmt.Errorf("connector %s 认证通道未受支持", connector)
	}
	if err != nil {
		// Transport errors can contain a backend response. Keep login errors credential-free.
		return fmt.Errorf("connector %s/%s 实时认证失败", connector, op)
	}
	var reply struct {
		Authenticated *bool `json:"authenticated"`
	}
	decoded := json.Unmarshal(result, &reply) == nil
	if mode == "http" && (!decoded || reply.Authenticated == nil) ||
		decoded && reply.Authenticated != nil && !*reply.Authenticated {
		return fmt.Errorf("connector %s/%s 认证未通过", connector, op)
	}
	return nil
}

func (b *connectorAuthBridge) directoryIdentity(ctx context.Context, user string) (*usersys.DirectoryIdentity, error) {
	var source userObjectSource = b.repo
	if b.managed != nil {
		source = managedUserObjects{manager: b.managed}
	}
	doc, err := source.Get(ctx, schemelib.KindUser, "global", user)
	if err != nil {
		return nil, err
	}
	return usersys.ReadDirectoryIdentity(doc.Content)
}

func (b *connectorAuthBridge) ChangePassword(ctx context.Context, connector, user, current, next string) error {
	ctx, cancel := context.WithTimeout(ctx, connectorAuthTimeout)
	defer cancel()
	settings, _, active := b.ldapScheme(connector)
	if !active {
		return fmt.Errorf("Scheme 未声明 LDAP 改密通道")
	}
	result, err := b.invokeLDAP(ctx, settings.LDAP, "password-change", map[string]any{
		"uid": user, "password": current, "newPassword": next,
	})
	var reply struct{ Changed bool }
	if err != nil || json.Unmarshal(result, &reply) != nil || !reply.Changed {
		return fmt.Errorf("LDAP 目录未确认密码修改")
	}
	return nil
}

func (b *connectorAuthBridge) ReadDirectory(ctx context.Context, connector, op, name string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, connectorAuthTimeout)
	defer cancel()
	settings, generation, active := b.ldapScheme(connector)
	if !active {
		return nil, fmt.Errorf("Scheme 未声明 LDAP 查询通道")
	}
	var field string
	switch op {
	case "group-search":
		return b.invokeLDAP(ctx, settings.LDAP, op, map[string]any{})
	case "user-search":
		filter := settings.LDAP.UserSyncFilter
		if filter == "" {
			filter = "(uid=*)"
		}
		return b.invokeLDAP(ctx, settings.LDAP, op, map[string]any{"filter": filter, "paged": true})
	case "user-get":
		field = "uid"
	case "group-get":
		field = "group"
	default:
		return nil, fmt.Errorf("未支持的用户目录操作")
	}
	return b.cache.Read(ctx, generation, settings.DirectoryCacheTTL, connector, op, name, func() ([]byte, error) {
		return b.invokeLDAP(ctx, settings.LDAP, op, map[string]any{field: name})
	})
}

func (b *connectorAuthBridge) ldapScheme(connector string) (scheme.UserSystem, uint64, bool) {
	if b.scheme == nil {
		return scheme.UserSystem{}, 0, false
	}
	settings, generation := b.scheme.UserSystem()
	return settings, generation, settings.Portal.Type == schemelib.PortalTypeLdap && settings.Portal.Connector == connector
}

var declaredLDAPCLI = &connectors.CLIChannel{Binary: "ldap-cli"}

func (b *connectorAuthBridge) invokeLDAP(ctx context.Context, ldap scheme.UserSystemLDAP, op string,
	fields map[string]any) ([]byte, error) {
	if ldap.GatewayURL != "" {
		raw, err := json.Marshal(fields)
		if err != nil {
			return nil, err
		}
		gateway := schemelib.ConnectorRuntime{
			BaseURL:  strings.TrimSpace(ldap.GatewayURL),
			TokenRef: strings.TrimSpace(ldap.GatewayTokenRef),
		}
		return b.callDirectory(ctx, connectorAuthConfig{settings: gateway}, op, raw)
	}
	address := ldap.Address
	if ldap.AddressRef != "" {
		resolved, err := b.ldapSecret(ldap.AddressRef)
		if err != nil {
			return nil, err
		}
		address = strings.TrimSpace(resolved)
	}
	endpoint, err := url.Parse(address)
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.Path != "" ||
		endpoint.RawQuery != "" || endpoint.Fragment != "" ||
		(endpoint.Scheme != "ldap" && endpoint.Scheme != "ldaps") || ldap.StartTLS && endpoint.Scheme != "ldap" {
		return nil, fmt.Errorf("LDAP 目录地址无效")
	}
	binding := map[string]any{
		"address": address, "baseDN": ldap.BaseDN, "usersOU": ldap.UsersOU,
		"groupsOU": ldap.GroupsOU, "startTLS": ldap.StartTLS,
	}
	if ldap.BindPasswordRef != "" && op != "user-auth" && op != "password-change" {
		password, err := b.ldapSecret(ldap.BindPasswordRef)
		if err != nil {
			return nil, err
		}
		binding["bindDN"], binding["bindPassword"] = ldap.BindDN, password
	}
	if ldap.CARef != "" {
		pem, err := b.ldapSecret(ldap.CARef)
		if err != nil {
			return nil, err
		}
		binding["caPEM"] = pem
	}
	fields["directory"] = binding
	raw, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	return declaredLDAPCLI.Invoke(ctx, op, raw)
}

func (b *connectorAuthBridge) ldapSecret(ref string) (string, error) {
	if b.secrets != nil {
		if secret, err := b.secrets.Resolve(ref); err == nil && secret != "" {
			return secret, nil
		}
	}
	return "", fmt.Errorf("LDAP 的 Scheme 凭据引用无法解析")
}

func (b *connectorAuthBridge) callDirectory(ctx context.Context, config connectorAuthConfig, op string, payload []byte) ([]byte, error) {
	endpoint, err := url.Parse(config.settings.BaseURL)
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil ||
		endpoint.RawQuery != "" || endpoint.Fragment != "" ||
		(endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return nil, fmt.Errorf("用户目录 HTTP 网关地址无效")
	}
	if op == "password-change" && endpoint.Scheme != "https" {
		return nil, fmt.Errorf("密码修改需要 HTTPS 网关")
	}
	var token string
	tokenRef := config.settings.TokenRef
	switch {
	case strings.HasPrefix(tokenRef, "secret:") && b.secrets != nil:
		token, err = b.secrets.Resolve(tokenRef)
	case strings.HasPrefix(tokenRef, "env:"):
		token = os.Getenv(strings.TrimPrefix(tokenRef, "env:"))
	}
	if err != nil || strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("用户目录 HTTP 网关凭据无法解析")
	}
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + "/ops/" + op
	endpoint.RawPath = ""
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	response, err := directoryHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("用户目录 HTTP 网关返回 %d", response.StatusCode)
	}
	responseLimit := 1 << 20
	if op == "group-search" || op == "user-search" {
		responseLimit = 16 << 20
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, int64(responseLimit)+1))
	if err != nil || len(data) > responseLimit {
		return nil, fmt.Errorf("用户目录 HTTP 网关响应不可读")
	}
	var envelope connectors.OpsResultEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil || !envelope.OK {
		return nil, fmt.Errorf("用户目录 HTTP 网关拒绝认证")
	}
	return envelope.Result, nil
}

// resolveEnv merges CLI environment declarations with spec.config taking precedence.
func (b *connectorAuthBridge) resolveEnv(decl connectorAuthConfig) ([]string, error) {
	merged := decl.settings.Env
	if len(merged) == 0 {
		return nil, nil
	}
	var out []string
	for k, rv := range merged {
		ref, _ := rv.(string)
		ref = strings.TrimSpace(ref)
		if ref == "" {
			return nil, fmt.Errorf("env %s: 声明值空", k)
		}
		switch {
		case strings.HasPrefix(ref, "secret:"):
			if b.secrets == nil {
				return nil, fmt.Errorf("env %s: secret 引用 %q 无法解析（秘密库未装配）", k, ref)
			}
			v, err := b.secrets.Resolve(ref)
			if err != nil {
				return nil, fmt.Errorf("env %s: %w", k, err)
			}
			out = append(out, k+"="+v)
		case strings.HasPrefix(ref, "env:"):
			v := os.Getenv(strings.TrimPrefix(ref, "env:"))
			if v == "" {
				return nil, fmt.Errorf("env %s: 环境变量未设或为空（%s）", k, ref)
			}
			out = append(out, k+"="+v)
		default:
			// 明文放行仅限非凭据端点词；凭据类键名出现明文=拒绝（声明面零明文红线）。
			if isCredentialKey(k) {
				return nil, fmt.Errorf("env %s: 凭据键不得声明明文（须 secret:/env: 引用）", k)
			}
			out = append(out, k+"="+ref)
		}
	}
	return out, nil
}

// isCredentialKey 凭据类环境变量键名（明文红线名单；端点/标识词不在列）。
func isCredentialKey(k string) bool {
	up := strings.ToUpper(k)
	return strings.Contains(up, "PASS") || strings.Contains(up, "SECRET") ||
		strings.Contains(up, "TOKEN") || strings.Contains(up, "KEY") || strings.Contains(up, "CRED")
}
