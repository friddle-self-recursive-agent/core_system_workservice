// authentik_test.go —— #254 SSO 认证源机械回归：
// authorize URL（state/nonce/PKCE）、token 兑换（client_secret 引用解析 + code_verifier）、
// userinfo 主体映射（groups→roles）、state 一次性/过期、logout end-session、会话账本落票。
package usersys

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// fakeAuthentik 最小 OIDC 端点（token/userinfo）——记录收到的表单供断言。
type fakeAuthentik struct {
	srv       *httptest.Server
	form      url.Values
	challenge string
	userinfo  map[string]any
}

func newFakeAuthentik(t *testing.T, groups []string) *fakeAuthentik {
	t.Helper()
	f := &fakeAuthentik{userinfo: map[string]any{
		"sub": "sub-1", "preferred_username": "friddle", "email": "friddle@example.com", "groups": groups,
	}}
	mux := http.NewServeMux()
	mux.HandleFunc("/application/o/token/", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("token form 不可解析: %v", err)
		}
		f.form = r.PostForm
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-1", "token_type": "Bearer", "expires_in": 3600})
	})
	mux.HandleFunc("/application/o/userinfo/", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer at-1" {
			t.Errorf("userinfo Authorization=%q", got)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(f.userinfo)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func authTestCfg(srvURL string) AuthentikConfig {
	return AuthentikConfig{
		Issuer:          srvURL,
		ClientID:        "client-1",
		ClientSecretRef: RefSecret + "authentik-client-secret",
		RedirectURI:     "https://fio.example/v1/auth/callback",
		AppSlug:         "core-console",
		GroupRoles:      map[string]string{"fio-admin": "role/global/admin", "fio-viewer": "role/global/viewer"},
	}
}

func TestAuthentikBeginURL(t *testing.T) {
	f := newFakeAuthentik(t, nil)
	a := NewAuthentik(res{}, authTestCfg(f.srv.URL))
	loginURL, state, err := a.Begin("/#/objects")
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if state == "" {
		t.Fatal("state 不应为空")
	}
	u, err := url.Parse(loginURL)
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != "/application/o/authorize/" {
		t.Fatalf("authorize 路径=%q", u.Path)
	}
	q := u.Query()
	if q.Get("state") != state || q.Get("nonce") == "" {
		t.Fatalf("state/nonce 缺失: %v", q)
	}
	if q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("PKCE 缺失: %v", q)
	}
	if q.Get("redirect_uri") != "https://fio.example/v1/auth/callback" {
		t.Fatalf("redirect_uri=%q", q.Get("redirect_uri"))
	}
	if strings.Contains(loginURL, "client_secret") || strings.Contains(loginURL, "val-") {
		t.Fatal("authorize URL 不得携带任何 secret 成分")
	}
	// 开放重定向防：站外回跳回落声明缺省。
	_, state2, err := a.Begin("https://evil.example/x")
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	flow := a.states[state2]
	a.mu.Unlock()
	if flow == nil || flow.RedirectAfter != "/#/home" {
		t.Fatalf("站外回跳应回落缺省: %+v", flow)
	}
}

func TestAuthentikExchangeAndWhoami(t *testing.T) {
	f := newFakeAuthentik(t, []string{"fio-admin", "unmapped"})
	a := NewAuthentik(res{}, authTestCfg(f.srv.URL))
	loginURL, state, err := a.Begin("/#/objects")
	if err != nil {
		t.Fatal(err)
	}
	challenge := mustQuery(t, loginURL).Get("code_challenge")

	ident, after, err := a.Exchange(context.Background(), "code-1", state)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if after != "/#/objects" {
		t.Fatalf("回跳=%q", after)
	}
	if ident.Username != "friddle" || ident.Email != "friddle@example.com" {
		t.Fatalf("主体=%+v", ident)
	}
	if len(ident.Roles) != 1 || ident.Roles[0] != "role/global/admin" {
		t.Fatalf("group→role 映射=%v（未声明组不得编造角色）", ident.Roles)
	}
	if f.form.Get("grant_type") != "authorization_code" || f.form.Get("code") != "code-1" {
		t.Fatalf("token 表单=%v", f.form)
	}
	if f.form.Get("client_secret") != "val-authentik-client-secret" {
		t.Fatalf("client_secret 应按引用解析，实得 %q", f.form.Get("client_secret"))
	}
	// PKCE：发出的 challenge 必等于 verifier 的 S256。
	if pkceChallenge(f.form.Get("code_verifier")) != challenge {
		t.Fatal("code_verifier 与 authorize challenge 不匹配")
	}
	// state 一次性（重放=ErrAuthState）。
	if _, _, err := a.Exchange(context.Background(), "code-1", state); !errors.Is(err, ErrAuthState) {
		t.Fatalf("state 重放应 ErrAuthState: %v", err)
	}
	// 独立 whoami 面（连接器 op 同源）。
	who, err := a.Whoami(context.Background(), "at-1")
	if err != nil {
		t.Fatalf("Whoami: %v", err)
	}
	if who.Subject != "sub-1" || who.Username != "friddle" {
		t.Fatalf("whoami 主体=%+v", who)
	}
}

func TestAuthentikClientIDRef(t *testing.T) {
	f := newFakeAuthentik(t, nil)
	t.Setenv("AUTHENTIK_CLIENT_ID", "resolved-client")
	cfg := authTestCfg(f.srv.URL)
	cfg.ClientID = ""
	cfg.ClientIDRef = RefEnv + "AUTHENTIK_CLIENT_ID"
	a := NewAuthentik(res{}, cfg)
	loginURL, state, err := a.Begin("/#/home")
	if err != nil || state == "" {
		t.Fatalf("clientIdRef Begin: %v", err)
	}
	if got := mustQuery(t, loginURL).Get("client_id"); got != "val-AUTHENTIK_CLIENT_ID" {
		t.Fatalf("client_id 应按引用解析，实得 %q", got)
	}
	if _, _, err := a.Exchange(context.Background(), "code-1", state); err != nil {
		t.Fatalf("clientIdRef Exchange: %v", err)
	}
	if f.form.Get("client_id") != "val-AUTHENTIK_CLIENT_ID" {
		t.Fatalf("token 表单 client_id=%q", f.form.Get("client_id"))
	}
	// 明文 clientIdRef=配置闸拒绝。
	bad := authTestCfg(f.srv.URL)
	bad.ClientID = ""
	bad.ClientIDRef = "plain-client"
	if err := bad.Validate(); !errors.Is(err, ErrAuthConfig) {
		t.Fatalf("明文 clientIdRef 应 ErrAuthConfig: %v", err)
	}
}

func TestAuthentikStateExpiryAndConfigGate(t *testing.T) {
	f := newFakeAuthentik(t, nil)
	a := NewAuthentik(res{}, authTestCfg(f.srv.URL))
	_, state, err := a.Begin("/#/home")
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.states[state].ExpiresAt = time.Now().Add(-time.Second)
	a.mu.Unlock()
	if _, _, err := a.Exchange(context.Background(), "c", state); !errors.Is(err, ErrAuthState) {
		t.Fatalf("过期 state 应 ErrAuthState: %v", err)
	}
	// 明文 secret=配置闸拒绝（声明面零明文）。
	bad := authTestCfg(f.srv.URL)
	bad.ClientSecretRef = "plaintext-secret"
	if err := bad.Validate(); !errors.Is(err, ErrAuthConfig) {
		t.Fatalf("明文 secret 应 ErrAuthConfig: %v", err)
	}
	if _, _, err := NewAuthentik(res{}, bad).Begin("/#/home"); !errors.Is(err, ErrAuthConfig) {
		t.Fatalf("Begin 应显式拒绝明文 secret: %v", err)
	}
	// 缺字段=显式缺口。
	var empty AuthentikConfig
	if err := empty.Validate(); !errors.Is(err, ErrAuthConfig) || !strings.Contains(err.Error(), "issuer") {
		t.Fatalf("空配置应列缺口: %v", err)
	}
}

func TestAuthentikIssuerWithAppPathAndLogout(t *testing.T) {
	cfg := authTestCfg("https://id.example/application/o/core-console/")
	cfg.AppSlug = ""
	a := NewAuthentik(res{}, cfg)
	if got := authBase(cfg.Issuer); got != "https://id.example" {
		t.Fatalf("authBase=%q", got)
	}
	if got := appSlugOf(normalizeAuthConfig(cfg)); got != "core-console" {
		t.Fatalf("issuer 路径应解析 slug，实得 %q", got)
	}
	u := a.LogoutURL("", "/#/home")
	if !strings.Contains(u, "/application/o/core-console/end-session/") {
		t.Fatalf("end-session URL=%q", u)
	}
	if !strings.Contains(u, "post_logout_redirect_uri=https%3A%2F%2Ffio.example%2F%23%2Fhome") {
		t.Fatalf("退出回跳须为绝对 URI: %q", u)
	}
	// 站外 postLogout 回落缺省。
	u2 := a.LogoutURL("idt", "https://evil.example")
	if strings.Contains(u2, "evil.example") {
		t.Fatalf("站外回跳不得透传: %q", u2)
	}
}

func TestLoginExternalSession(t *testing.T) {
	st := newMemStore()
	l := New(WithSessionTTL(time.Hour))
	now := time.Now()
	sess, err := l.LoginExternal(st, ExternalIdentity{
		Subject: "sub-1", Username: "friddle", Email: "f@example.com",
		Groups: []string{"fio-admin"}, Roles: []string{"role/global/admin"},
	}, now)
	if err != nil || sess == nil {
		t.Fatalf("外部登录应签发会话: %v", err)
	}
	if sess.User != "user/global/friddle" || sess.AuthSource != "authentik" {
		t.Fatalf("会话=%+v", sess)
	}
	got, ok := l.Touch(sess.Token, now.Add(time.Minute))
	if !ok || len(got.Roles) != 1 || got.Display != "friddle" {
		t.Fatalf("会话续期/主体=%+v ok=%v", got, ok)
	}
	// 会话投影零票据回显且带来源。
	rows := l.Sessions(now)
	if len(rows) != 1 || rows[0].Token != "" || rows[0].AuthSource != "authentik" {
		t.Fatalf("会话投影=%+v", rows)
	}
	// 空主体=拒绝（不造匿名会话）。
	if _, err := l.LoginExternal(st, ExternalIdentity{}, now); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("空主体应拒绝: %v", err)
	}
	if st.lastSeen["user/global/friddle"].IsZero() {
		t.Fatal("外部登录应 best-effort 回写 lastSeen")
	}
}

func mustQuery(t *testing.T, raw string) url.Values {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(fmt.Errorf("URL 不可解析: %w", err))
	}
	return u.Query()
}
