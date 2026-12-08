// issue390_auditauth_test.go —— #390：resolveAuditAuth 优先级与 bootstrap 缺省词形。
package main

import (
	"fmt"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/pageaudit"
)

type mapStore map[string]string

func (m mapStore) Secret(name string) (string, error) {
	if v, ok := m[name]; ok {
		return v, nil
	}
	return "", fmt.Errorf("secret %q 缺席", name)
}

func Test390ResolveAuditAuthPriority(t *testing.T) {
	store := mapStore{"page-audit/console-token": "core_token=from-secret"}
	deps := builtinDeps{Secrets: store}
	t.Setenv(pageaudit.EnvAuthTokenName, "boot-tok")

	// ① 显式 authCookie 最高优先。
	in := pageaudit.Input{AuthCookie: "core_token=explicit", AuthSecret: "secret:page-audit/console-token"}
	if err := resolveAuditAuth(&in, deps); err != nil {
		t.Fatalf("authCookie 直用失败: %v", err)
	}
	if in.AuthCookie != "core_token=explicit" {
		t.Fatalf("显式 authCookie 应直用: %q", in.AuthCookie)
	}

	// ② authSecret 引用式。
	in = pageaudit.Input{AuthSecret: "secret:page-audit/console-token"}
	if err := resolveAuditAuth(&in, deps); err != nil {
		t.Fatalf("authSecret 解析失败: %v", err)
	}
	if in.AuthCookie != "core_token=from-secret" {
		t.Fatalf("authSecret 词形不符: %q", in.AuthCookie)
	}

	// ③ auditAuth.tokenRef 引用式（#390 新词形）。
	in = pageaudit.Input{AuditAuth: &pageaudit.AuditAuthSpec{TokenRef: "secret:page-audit/console-token"}}
	if err := resolveAuditAuth(&in, deps); err != nil {
		t.Fatalf("auditAuth.tokenRef 解析失败: %v", err)
	}
	if in.AuthCookie != "core_token=from-secret" {
		t.Fatalf("tokenRef 词形不符: %q", in.AuthCookie)
	}

	// ③b tokenRef 解析裸 token → 组 core_token cookie 词形。
	store2 := mapStore{"raw/tok": "raw-boot-tok"}
	in = pageaudit.Input{AuditAuth: &pageaudit.AuditAuthSpec{TokenRef: "secret:raw/tok"}}
	if err := resolveAuditAuth(&in, builtinDeps{Secrets: store2}); err != nil {
		t.Fatalf("裸 token 解析失败: %v", err)
	}
	if in.AuthCookie != "core_token=raw-boot-tok" {
		t.Fatalf("裸 token 应组 cookie 词形: %q", in.AuthCookie)
	}

	// ④ 缺省=运行实例自身 bootstrap token。
	in = pageaudit.Input{}
	if err := resolveAuditAuth(&in, deps); err != nil {
		t.Fatalf("bootstrap 缺省失败: %v", err)
	}
	if in.AuthCookie != "core_token=boot-tok" {
		t.Fatalf("缺省应取 bootstrap token: %q", in.AuthCookie)
	}

	// ⑤ token 未设（鉴权关断部署）=不注入，匿名即可达。
	t.Setenv(pageaudit.EnvAuthTokenName, "")
	in = pageaudit.Input{}
	if err := resolveAuditAuth(&in, deps); err != nil {
		t.Fatalf("无 token 缺省失败: %v", err)
	}
	if in.AuthCookie != "" {
		t.Fatalf("token 未设不应注入: %q", in.AuthCookie)
	}
}
