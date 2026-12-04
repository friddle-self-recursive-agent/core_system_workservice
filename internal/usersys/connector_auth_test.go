// connector_auth_test.go —— stand-user-system#3 回归：tokenRefs connector: 词形实时认证。
// 覆盖：命中（非 error=会话签发）、connector 报错=401 不 fallback、face 缺席=fail-closed、
// 词形不合规不外呼、got 空=不外呼、与 secret:/env: 词形共存零翻转、SplitRefs 分拣、
// SplitConnectorRef 词形闸。
package usersys

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fakeConnectorAuth connector 实时认证假体（记录调用，按声明词通过/拒绝）。
type fakeConnectorAuth struct {
	calls  []string // connector/op/user 留痕（凭据零留痕——红线）
	allow  map[string]error
	gotPwd map[string]string
}

func (f *fakeConnectorAuth) Auth(_ context.Context, connector, op, user, password string) error {
	key := connector + "/" + op
	f.calls = append(f.calls, key+"@"+user)
	if f.gotPwd == nil {
		f.gotPwd = map[string]string{}
	}
	f.gotPwd[key] = password
	if err, ok := f.allow[key]; ok {
		return err
	}
	return errors.New("connector 未声明放行")
}

func TestLoginConnectorRefHit(t *testing.T) {
	st := newMemStore()
	fc := &fakeConnectorAuth{allow: map[string]error{"connectops-ldap/user-auth": nil}}
	l := New(WithConnectorAuth(fc))
	now := time.Now()
	sess, err := l.LoginRefs(st, "user/global/builtin-user", "pw-ldap", now,
		nil, []string{RefConnector + "connectops-ldap:user-auth"})
	if err != nil {
		t.Fatalf("connector 命中应签发会话: %v", err)
	}
	if sess.User != "user/global/builtin-user" {
		t.Fatalf("主体错: %q", sess.User)
	}
	if len(fc.calls) != 1 || fc.calls[0] != "connectops-ldap/user-auth@builtin-user" {
		t.Fatalf("connector 调用留痕不符: %v", fc.calls)
	}
	if fc.gotPwd["connectops-ldap/user-auth"] != "pw-ldap" {
		t.Fatalf("候选凭据未如实送达 connector")
	}
	if len(st.events) == 0 || st.events[0][0] != "UserLogin" {
		t.Fatalf("UserLogin 事件缺失: %v", st.events)
	}
}

func TestLoginConnectorRefErrorIsUnauthorized(t *testing.T) {
	st := newMemStore()
	fc := &fakeConnectorAuth{allow: map[string]error{"connectops-ldap/user-auth": errors.New("ldap-utils 缺席")}}
	l := New(WithConnectorAuth(fc))
	if _, err := l.LoginRefs(st, "user/global/builtin-user", "pw", time.Now(),
		nil, []string{RefConnector + "connectops-ldap:user-auth"}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("connector 报错=401 fail-closed，实得 %v", err)
	}
	// 绝不 fallback 放行：多词形全不命中仍拒绝
	if _, err := l.LoginRefs(st, "user/global/builtin-user", "pw", time.Now(),
		nil, []string{RefConnector + "connectops-ldap:user-auth", RefConnector + "other:op"}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("多词形全败应 401，实得 %v", err)
	}
}

func TestLoginConnectorRefFaceAbsentFailsClosed(t *testing.T) {
	st := newMemStore()
	l := New() // face 缺席
	if _, err := l.LoginRefs(st, "user/global/builtin-user", "pw", time.Now(),
		nil, []string{RefConnector + "connectops-ldap:user-auth"}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("face 缺席=fail-closed 401，实得 %v", err)
	}
}

func TestLoginConnectorRefWordShape(t *testing.T) {
	st := newMemStore()
	fc := &fakeConnectorAuth{allow: map[string]error{"connectops-ldap/user-auth": nil}}
	l := New(WithConnectorAuth(fc))
	now := time.Now()
	// 词形不合规=不外呼不命中
	for _, bad := range []string{"connector:nocolon", "connector:a:b:c", "connector::op", "connector:name:"} {
		if _, err := l.LoginRefs(st, "user/global/builtin-user", "pw", now, nil, []string{bad}); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("词形 %q 应不命中，实得 %v", bad, err)
		}
	}
	if len(fc.calls) != 0 {
		t.Fatalf("不合规词形不得外呼: %v", fc.calls)
	}
	// got 空=不外呼（且两清单全空/值全空→ErrNoCredentials 语义保持）
	if _, err := l.Login(st, "user/global/builtin-user", "", now, nil); !errors.Is(err, ErrNoCredentials) {
		t.Fatalf("期望空集=ErrNoCredentials，实得 %v", err)
	}
	if _, err := l.LoginRefs(st, "user/global/builtin-user", "", now,
		nil, []string{RefConnector + "connectops-ldap:user-auth"}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("got 空应不外呼直接 401，实得 %v", err)
	}
	if len(fc.calls) != 0 {
		t.Fatalf("got 空不得外呼: %v", fc.calls)
	}
}

func TestLoginConnectorRefCoexistsWithSecretEnv(t *testing.T) {
	st := newMemStore()
	fc := &fakeConnectorAuth{allow: map[string]error{}} // connector 全拒
	l := New(WithConnectorAuth(fc))
	now := time.Now()
	refs := []string{RefSecret + "console", RefConnector + "connectops-ldap:user-auth"}
	vals, conn := SplitRefs(refs)
	// secret 值命中路径零翻转
	if _, err := l.LoginRefs(st, "user/global/builtin-user", "val-console", now, ParseRefs(res{}, vals), conn); err != nil {
		t.Fatalf("secret:/env: 既有词形应零翻转: %v", err)
	}
	// secret 未命中但 connector 命中
	fc.allow["connectops-ldap/user-auth"] = nil
	if _, err := l.LoginRefs(st, "user/global/builtin-user", "pw-ldap", now, ParseRefs(res{}, vals), conn); err != nil {
		t.Fatalf("混合清单 connector 命中失败: %v", err)
	}
	// 全不命中=401（connector 撤回放行——凭据错误照拒）
	fc.allow["connectops-ldap/user-auth"] = errors.New("bind 失败")
	if _, err := l.LoginRefs(st, "user/global/builtin-user", "nope", now, ParseRefs(res{}, vals), conn); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("全不命中应 401，实得 %v", err)
	}
}

func TestSplitConnectorRef(t *testing.T) {
	if n, op, ok := SplitConnectorRef("connector:connectops-ldap:user-auth"); !ok || n != "connectops-ldap" || op != "user-auth" {
		t.Fatalf("合规词形解析错: %q %q %v", n, op, ok)
	}
	for _, bad := range []string{"secret:x", "env:y", "connector:", "connector:a", "connector:a:b:c", "connector::op"} {
		if _, _, ok := SplitConnectorRef(bad); ok {
			t.Fatalf("词形 %q 应不合规", bad)
		}
	}
}

func TestSplitRefs(t *testing.T) {
	plain, conn := SplitRefs([]string{
		RefSecret + "console", RefConnector + "connectops-ldap:user-auth", RefEnv + "BAK",
		RefConnector + "connectops-ldap:user-auth",
	})
	if len(plain) != 2 || plain[0] != RefSecret+"console" || plain[1] != RefEnv+"BAK" {
		t.Fatalf("plain 分拣错: %v", plain)
	}
	if len(conn) != 2 || conn[0] != conn[1] || conn[0] != RefConnector+"connectops-ldap:user-auth" {
		t.Fatalf("connector 分拣错: %v", conn)
	}
}
