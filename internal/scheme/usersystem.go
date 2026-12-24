package scheme

import (
	"bytes"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

var UserSystemAccountName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

const UserSystemRootAgent = "Agent/builtin/builtinRoot"
const UserSystemRootRole = "role/global/admin"

type UserSystemPortal struct {
	Action             string `json:"action" yaml:"action"`
	Type               string `json:"type" yaml:"type"`
	Connector          string `json:"connector,omitempty" yaml:"connector,omitempty"`
	Directory          string `json:"directory,omitempty" yaml:"directory,omitempty"`
	DirectoryConnector string `json:"directoryConnector,omitempty" yaml:"directoryConnector,omitempty"`
}

func (p UserSystemPortal) Validate() error {
	if p.Directory != "" && p.Directory != "feishu" {
		return fmt.Errorf("无效的用户目录类型")
	}
	if p.DirectoryConnector != "" && (p.Directory != "feishu" || !UserSystemAccountName.MatchString(p.DirectoryConnector)) {
		return fmt.Errorf("无效的用户目录连接器")
	}
	if p.Type == "" && p.Action == "" && p.Connector == "" {
		return nil
	}
	switch p.Action {
	case "attach":
		switch p.Type {
		case schemelib.PortalTypeLdap, schemelib.PortalTypeInner, schemelib.PortalTypeOther:
			if UserSystemAccountName.MatchString(p.Connector) {
				return nil
			}
		case schemelib.PortalTypeSso:
			if p.Connector == "" {
				return nil
			}
		}
	case "create":
		if p.Type == schemelib.PortalTypeBuiltin && p.Connector == "" {
			return nil
		}
	}
	return fmt.Errorf("无效的门户接入方式或连接器引用")
}

type UserSystemLDAP struct {
	AdminGroup      string `yaml:"adminGroup"`
	Address         string `yaml:"address"`
	AddressRef      string `yaml:"addressRef"`
	BaseDN          string `yaml:"baseDN"`
	UsersOU         string `yaml:"usersOU"`
	GroupsOU        string `yaml:"groupsOU"`
	UserSyncFilter  string `yaml:"userSyncFilter"`
	StartTLS        bool   `yaml:"startTLS"`
	BindDN          string `yaml:"bindDN"`
	BindPasswordRef string `yaml:"bindPasswordRef"`
	CARef           string `yaml:"caRef"`
	GatewayURL      string `yaml:"gatewayURL"`
	GatewayTokenRef string `yaml:"gatewayTokenRef"`
}

type UserSystem struct {
	Portal      UserSystemPortal      `yaml:"portal,omitempty"`
	BuiltinRoot UserSystemBuiltinRoot `yaml:"builtinRoot,omitempty"`
	LDAP        UserSystemLDAP        `yaml:"ldap,omitempty"`
	LDAPGateway struct {
		Listen         string `yaml:"listen"`
		TokenRef       string `yaml:"tokenRef"`
		CertificateRef string `yaml:"certificateRef"`
		KeyRef         string `yaml:"keyRef"`
	} `yaml:"ldapGateway,omitempty"`
	SSOGroupTokenRef  string        `yaml:"ssoGroupTokenRef,omitempty"`
	DirectoryCacheTTL time.Duration `yaml:"directoryCacheTTL"`
}

type UserSystemBuiltinRoot struct {
	Account     string `json:"account" yaml:"account"`
	AgentRef    string `json:"agentRef" yaml:"agentRef"`
	RoleRef     string `json:"roleRef" yaml:"roleRef"`
	PasswordRef string `json:"-" yaml:"passwordRef"`
}

func (r UserSystemBuiltinRoot) Validate() error {
	ref, ok := strings.CutPrefix(r.PasswordRef, "secret:")
	if !UserSystemAccountName.MatchString(r.Account) || r.AgentRef != UserSystemRootAgent ||
		r.RoleRef != UserSystemRootRole || !ok || ref == "" || strings.ContainsAny(ref, " \t\r\n") {
		return fmt.Errorf("内置根账号需要账号、Root Agent、global/admin 和密码 Secret 引用")
	}
	return nil
}

func (s *Scheme) UserSystem() (UserSystem, uint64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.userSystem, s.generation.Load()
}

func (s *Scheme) loadUserSystem() error {
	raw, exists := s.Spec.Runtime["userSystem"]
	if !exists {
		return nil
	}
	// Older Scheme documents used a scalar for the unconfigured portal.
	if legacy, ok := raw.(string); ok && legacy == "builtin" {
		return nil
	}
	body, err := yaml.Marshal(raw)
	if err != nil {
		return fmt.Errorf("scheme: runtime.userSystem 无法读取")
	}
	decoder := yaml.NewDecoder(bytes.NewReader(body))
	decoder.KnownFields(true)
	if err := decoder.Decode(&s.userSystem); err != nil || raw == nil {
		return fmt.Errorf("scheme: runtime.userSystem 字段无效")
	}
	svc := s.userSystem
	if err := svc.Portal.Validate(); err != nil {
		return fmt.Errorf("scheme: runtime.userSystem.portal: %w", err)
	}
	if svc.BuiltinRoot != (UserSystemBuiltinRoot{}) {
		if err := svc.BuiltinRoot.Validate(); err != nil {
			return fmt.Errorf("scheme: runtime.userSystem.builtinRoot: %w", err)
		}
	}
	if svc.DirectoryCacheTTL < 0 || svc.DirectoryCacheTTL > 10*time.Minute {
		return fmt.Errorf("scheme: runtime.userSystem.directoryCacheTTL 必须在 0s 到 10m 内")
	}
	if svc.SSOGroupTokenRef != "" {
		key, ok := strings.CutPrefix(svc.SSOGroupTokenRef, "secret:")
		if !ok || key == "" || strings.ContainsAny(key, " \t\r\n") {
			return fmt.Errorf("scheme: runtime.userSystem.ssoGroupTokenRef 需要 Secret 引用")
		}
	}
	l := svc.LDAP
	if l.AdminGroup != "" && !UserSystemAccountName.MatchString(l.AdminGroup) {
		return fmt.Errorf("scheme: runtime.userSystem.ldap.adminGroup 需要有效的 LDAP 组名")
	}
	if filter := l.UserSyncFilter; filter != "" && (len(filter) > 4096 ||
		!strings.HasPrefix(filter, "(") || !strings.HasSuffix(filter, ")") || strings.ContainsAny(filter, "\x00\r\n")) {
		return fmt.Errorf("scheme: runtime.userSystem.ldap.userSyncFilter 需要有效的 LDAP 过滤器")
	}
	if l == (UserSystemLDAP{}) && svc.Portal.Type != schemelib.PortalTypeLdap {
		return nil
	}
	for _, ref := range []string{l.AddressRef, l.BindPasswordRef, l.CARef, l.GatewayTokenRef} {
		if ref != "" && (!strings.HasPrefix(ref, "secret:") || strings.TrimSpace(strings.TrimPrefix(ref, "secret:")) == "") {
			return fmt.Errorf("scheme: runtime.userSystem.ldap 凭据须使用 secret: 引用")
		}
	}
	if l.GatewayURL != "" {
		if !directoryEndpoint(l.GatewayURL, "https") || l.GatewayTokenRef == "" || l.Address != "" || l.AddressRef != "" {
			return fmt.Errorf("scheme: runtime.userSystem.ldap 网关须声明 HTTPS 地址和 token 引用")
		}
		return nil
	}
	if (l.Address == "") == (l.AddressRef == "") || (l.Address != "" && !directoryEndpoint(l.Address, "ldap", "ldaps")) ||
		strings.TrimSpace(l.BaseDN) == "" ||
		(l.BindDN == "") != (l.BindPasswordRef == "") ||
		(l.StartTLS && l.Address != "" && !strings.HasPrefix(l.Address, "ldap://")) {
		return fmt.Errorf("scheme: runtime.userSystem.ldap 需要有效的目录地址、Base DN 和成对的绑定凭据")
	}
	return nil
}

func directoryEndpoint(value string, protocols ...string) bool {
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	for _, protocol := range protocols {
		if u.Scheme == protocol && (protocol == "https" || u.Path == "") {
			return true
		}
	}
	return false
}
