// usersys_tokenrefs436_test.go —— issue #436 回归：登录读 User 期望面全链（声明在册→登录；
// 真缺席→拒绝词形成因分立）。锁死「声明在册却报 tokenRefs 缺席」的判定断链不再回归：
// connector: 词形必进 ConnectorRefs 实时认证；主体不在册/tokenRefs 未声明在 ErrNoCredentials
// 词形中据实分立（NoCredReason 透传，errors.Is 判定零翻转）。
package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
	"gopkg.in/yaml.v3"
)

// fakeUserRepoW User 对象文档库假体（Get 同形半边；缺席=repository.ErrNotFound 真词形包装）。
type fakeUserRepoW struct {
	docs map[string]*repository.Object
}

func (f *fakeUserRepoW) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	if o, ok := f.docs[kind+"/"+scope+"/"+name]; ok {
		return o, nil
	}
	return nil, errors.Join(repository.ErrNotFound, errors.New(kind+"/"+scope+"/"+name))
}

// fakeResolver 秘密引用取值假体（secret:user/friddle/password→固定值；缺席引用=错）。
type fakeResolver struct{ vals map[string]string }

func (f fakeResolver) Resolve(source string) (string, error) {
	if v, ok := f.vals[source]; ok {
		return v, nil
	}
	return "", errors.New("secret 引用缺席: " + source)
}

// fakeConnectorFace usersys.ConnectorAuthFace 假体（记录调用与候选凭据；passPwd 非空时
// 仅凭据一致才放行——模拟 connector 实时 bind 语义）。
type fakeConnectorFace struct {
	calls   []string
	passPwd string // 空=按 allow 表放行；非空=凭据比对放行
	allow   map[string]error
	gotPwd  map[string]string
}

func (f *fakeConnectorFace) Auth(_ context.Context, connector, op, user, password string) error {
	key := connector + "/" + op
	f.calls = append(f.calls, key+"@"+user)
	if f.gotPwd == nil {
		f.gotPwd = map[string]string{}
	}
	f.gotPwd[key] = password
	if f.passPwd != "" {
		if password == f.passPwd {
			return nil
		}
		return errors.New("connector 认证未通过")
	}
	if err, ok := f.allow[key]; ok {
		return err
	}
	return errors.New("未声明放行")
}

func userDoc(t *testing.T, tokenRefs []string) *repository.Object {
	t.Helper()
	doc := map[string]any{
		"apiVersion": "core/v1", "kind": "User",
		"metadata": map[string]any{"name": "friddle", "scope": "global"},
		"spec":     map[string]any{"auth": map[string]any{"mode": "token", "tokenRefs": tokenRefs}},
	}
	raw, err := yaml.Marshal(doc)
	if err != nil {
		t.Fatalf("user doc 编码: %v", err)
	}
	return &repository.Object{Kind: "User", Name: "friddle", Scope: "global", Content: raw}
}

// TestLoginDeclaredTokenRefsFullChain 声明在册（connector:+secret: 各一条）→ 登录全链：
// connector: 进 ConnectorRefs 实时认证（mock face 断言被调用且主体尾名正确），
// secret: 解析值参与比对；正确凭据=会话签发，错误凭据=ErrUnauthorized。
func TestLoginDeclaredTokenRefsFullChain(t *testing.T) {
	repo := &fakeUserRepoW{docs: map[string]*repository.Object{
		"User/global/friddle": userDoc(t, []string{"connector:connectops-ldap:user-auth", "secret:user/friddle/password"}),
	}}
	resolver := fakeResolver{vals: map[string]string{"secret:user/friddle/password": "pw-secret"}}
	face := &fakeConnectorFace{passPwd: "pw-ldap"}
	ledger := usersys.New(usersys.WithConnectorAuth(face))

	expected := userTokenRefsFn(repo, resolver)("user/global/friddle")
	if len(expected.ConnectorRefs) != 1 || expected.ConnectorRefs[0] != "connector:connectops-ldap:user-auth" {
		t.Fatalf("connector: 词形应进 ConnectorRefs: %+v", expected)
	}
	if len(expected.Values) != 1 || expected.Values[0][0] != "pw-secret" {
		t.Fatalf("secret: 词形应解析成值集: %+v", expected)
	}
	now := time.Now()
	// connector 实时认证命中=登录成功（声明在册不得再判「缺席」）。
	sess, err := ledger.LoginRefs(nil, "user/global/friddle", "pw-ldap", now, expected.Values, expected.ConnectorRefs)
	if err != nil {
		t.Fatalf("声明在册登录应成功: %v", err)
	}
	if sess.Token == "" {
		t.Fatalf("会话未签发")
	}
	if len(face.calls) != 1 || face.calls[0] != "connectops-ldap/user-auth@friddle" {
		t.Fatalf("connector face 应被调用一次且主体尾名正确: %v", face.calls)
	}
	// 错误凭据：secret 值不中 + connector 拒=ErrUnauthorized（非 ErrNoCredentials）。
	if _, err := ledger.LoginRefs(nil, "user/global/friddle", "pw-wrong", now, expected.Values, expected.ConnectorRefs); !errors.Is(err, usersys.ErrUnauthorized) {
		t.Fatalf("错误凭据应 ErrUnauthorized: %v", err)
	}
	// secret 值直比对也命中（值集通路零翻转）。
	if _, err := ledger.LoginRefs(nil, "user/global/friddle", "pw-secret", now, expected.Values, expected.ConnectorRefs); err != nil {
		t.Fatalf("secret 值比对应命中: %v", err)
	}
}

// TestLoginAbsentUserWordShape 主体真不在册 → ErrNoCredentials 且成因词分立（不在册≠
// 「声明缺席」≠「读面断链」）；errors.Is 判定保持（#307 env-token 直通零翻转）。
func TestLoginAbsentUserWordShape(t *testing.T) {
	repo := &fakeUserRepoW{docs: map[string]*repository.Object{}} // 库空=主体缺席
	ledger := usersys.New()
	expected := userTokenRefsFn(repo, nil)("user/global/friddle.l")
	if _, err := ledger.LoginRefs(nil, "user/global/friddle.l", "pw", time.Now(), expected.Values, expected.ConnectorRefs); !errors.Is(err, usersys.ErrNoCredentials) {
		t.Fatalf("主体缺席应 ErrNoCredentials: %v", err)
	}
	if !strings.Contains(expected.NoCredReason, "不在册") {
		t.Fatalf("缺席成因词应含「不在册」: %q", expected.NoCredReason)
	}
	if !strings.Contains(expected.NoCredReason, "friddle.l") {
		t.Fatalf("成因词应点名缺席主体: %q", expected.NoCredReason)
	}
}

// TestLoginUndeclaredRefsWordShape 对象在册但 tokenRefs 未声明 → ErrNoCredentials + 「未声明」
// 成因词（指引 apply tokenRefs，不再泛报「缺席」误导为读面断链）。
func TestLoginUndeclaredRefsWordShape(t *testing.T) {
	repo := &fakeUserRepoW{docs: map[string]*repository.Object{
		"User/global/friddle": userDoc(t, nil), // mode: token 但零 tokenRefs
	}}
	ledger := usersys.New()
	expected := userTokenRefsFn(repo, nil)("user/global/friddle")
	_, err := ledger.LoginRefs(nil, "user/global/friddle", "pw", time.Now(), expected.Values, expected.ConnectorRefs)
	if !errors.Is(err, usersys.ErrNoCredentials) {
		t.Fatalf("tokenRefs 未声明应 ErrNoCredentials: %v", err)
	}
	if !strings.Contains(expected.NoCredReason, "未声明") {
		t.Fatalf("成因词应含「未声明」: %q", expected.NoCredReason)
	}
}
