package apiserver

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const builtinRootPrefix = "builtin-root:"

func WithBuiltinRootSecretResolver(resolve usersys.SecretResolver) Option {
	return func(o *options) { o.builtinRootSecret = resolve }
}

func currentBuiltinRoot(sch *scheme.Scheme) scheme.UserSystemBuiltinRoot {
	if sch != nil {
		settings, _ := sch.UserSystem()
		if settings.Portal.Type == schemelib.PortalTypeBuiltin {
			return settings.BuiltinRoot
		}
	}
	return scheme.UserSystemBuiltinRoot{}
}

func builtinRootPassword(o *options, root scheme.UserSystemBuiltinRoot) (string, error) {
	if o != nil && o.builtinRootSecret != nil {
		if value, err := o.builtinRootSecret.Resolve(root.PasswordRef); err == nil && value != "" {
			return value, nil
		}
	}
	return "", fmt.Errorf("内置根账号的密码 Secret 暂不可用")
}

func prepareBuiltinRoot(o *options, current scheme.UserSystemBuiltinRoot, account, password, ref string) (*scheme.UserSystemBuiltinRoot, string, error) {
	next := scheme.UserSystemBuiltinRoot{Account: account, AgentRef: scheme.UserSystemRootAgent,
		RoleRef: scheme.UserSystemRootRole, PasswordRef: ref}
	if password != "" && ref != "" {
		return nil, "", fmt.Errorf("请填写密码或引用已有的密码 Secret")
	}
	if password == "" && ref == "" && current.Account == account {
		next.PasswordRef = current.PasswordRef
	}
	var newSecret string
	if password != "" {
		if o == nil || o.secrets == nil || o.builtinRootSecret == nil {
			return nil, "", fmt.Errorf("当前实例未配置可用的根账号密码 Secret 存储")
		}
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return nil, "", fmt.Errorf("无法分配根账号密码 Secret")
		}
		newSecret = "builtin-root-password/" + hex.EncodeToString(id[:])
		next.PasswordRef = "secret:" + newSecret
	}
	if err := next.Validate(); err != nil {
		return nil, "", err
	}
	if newSecret == "" {
		if _, err := builtinRootPassword(o, next); err != nil {
			return nil, "", err
		}
	}
	return &next, newSecret, nil
}

func discardUnusedBuiltinRootSecret(d *deps, obj *repository.Object, name string) {
	committed, err := d.objects.Get(context.Background(), obj.Kind, obj.Scope, obj.Name)
	if errors.Is(err, repository.ErrNotFound) {
		_ = d.o.secrets.Delete(name)
		return
	}
	if err != nil || committed == nil {
		return
	}
	if committedScheme, err := scheme.Load(committed.Content); err == nil {
		settings, _ := committedScheme.UserSystem()
		if settings.BuiltinRoot.PasswordRef != "secret:"+name {
			_ = d.o.secrets.Delete(name)
		}
	}
}

func builtinRootSource(root scheme.UserSystemBuiltinRoot) string {
	data, _ := json.Marshal([]string{root.Account, root.AgentRef, root.RoleRef, root.PasswordRef})
	return fmt.Sprintf("%s%x", builtinRootPrefix, sha256.Sum256(data))
}

func builtinRootRoles(sch *scheme.Scheme) func(context.Context, *usersys.LoginSession) []string {
	return func(_ context.Context, sess *usersys.LoginSession) []string {
		root := currentBuiltinRoot(sch)
		if sess == nil || root.Account == "" || sess.User != "user/global/"+root.Account || sess.AuthSource != builtinRootSource(root) {
			return nil
		}
		return []string{root.RoleRef}
	}
}
