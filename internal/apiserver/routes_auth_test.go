// routes_auth_test.go —— #254 控制台 SSO 登录 HTTP 面回归：login-url（state/PKCE）、
// callback（兑换→写现有会话账→Set-Cookie→回跳）、/v1/users/me 主体、退出、会话主体注入。
package apiserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
)

// envResolver 只支持 env:（测试用；secret: 走真实 secretstore 的单元测试在 connector 面）。
type envResolver struct{}

func (envResolver) Resolve(source string) (string, error) {
	if v, ok := strings.CutPrefix(source, "env:"); ok {
		if got := os.Getenv(v); got != "" {
			return got, nil
		}
	}
	return "", fmt.Errorf("引用不可解析: %s", source)
}

// fakeUsersStore UsersStore 内存假体（事件/会话落点可断言）。
type fakeUsersStore struct {
	lastSeen map[string]time.Time
	events   []string
}

func newFakeUsersStore() *fakeUsersStore { return &fakeUsersStore{lastSeen: map[string]time.Time{}} }

func (f *fakeUsersStore) UpsertBinding(string, usersys.Binding) error { return nil }
func (f *fakeUsersStore) ListBindings() ([]usersys.Binding, error)    { return nil, nil }
func (f *fakeUsersStore) UpsertPrefs(usersys.Prefs) error             { return nil }
func (f *fakeUsersStore) GetPrefs(string) (usersys.Prefs, bool, error) {
	return usersys.Prefs{}, false, nil
}
func (f *fakeUsersStore) TouchLastSeen(user string, at time.Time) error {
	f.lastSeen[user] = at
	return nil
}
func (f *fakeUsersStore) Publish(typ, user, dedupKey, level string) {
	f.events = append(f.events, typ)
}

// fakeSSOIdP 最小 authentik 端点。
func fakeSSOIdP(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/application/o/token/", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("client_secret") != "sso-secret" || r.PostForm.Get("code") != "code-1" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-1", "token_type": "Bearer"})
	})
	mux.HandleFunc("/application/o/userinfo/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer at-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sub": "sub-1", "preferred_username": "friddle", "email": "f@example.com",
			"groups": []string{"fio-admin"},
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func ssoTestServer(t *testing.T) (*httptest.Server, *usersys.Ledger, *fakeUsersStore, *usersys.AuthentikConfig) {
	t.Helper()
	t.Setenv("AUTHENTIK_CLIENT_SECRET", "sso-secret")
	idp := fakeSSOIdP(t)
	ledger := usersys.New()
	store := newFakeUsersStore()
	cfg := &usersys.AuthentikConfig{
		Issuer: idp.URL, ClientID: "cid", ClientSecretRef: "env:AUTHENTIK_CLIENT_SECRET",
		RedirectURI: "https://fio.example/v1/auth/callback", AppSlug: "core-console",
		GroupRoles: map[string]string{"fio-admin": "role/global/admin"},
	}
	authn := usersys.NewAuthentik(envResolver{}, usersys.AuthentikConfig{})
	ts := httptest.NewServer(New(testScheme(t), nil, nil, nil, nil, nil, nil, nil, nil,
		WithUsers(ledger, store, nil, nil),
		WithAuthentik(authn, func() (*usersys.AuthentikConfig, error) { return cfg, nil })))
	t.Cleanup(ts.Close)
	return ts, ledger, store, cfg
}

func noRedirectClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func TestSSOLoginCallbackAndMe(t *testing.T) {
	ts, _, store, _ := ssoTestServer(t)
	// login-url
	resp, err := http.Get(ts.URL + "/v1/auth/login-url?format=json&redirectAfter=/%23/objects")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login-url status=%d", resp.StatusCode)
	}
	var lr struct {
		URL   string `json:"url"`
		State string `json:"state"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&lr); err != nil || lr.State == "" {
		t.Fatalf("login-url 回执=%+v err=%v", lr, err)
	}
	u, _ := url.Parse(lr.URL)
	if u.Query().Get("code_challenge_method") != "S256" || strings.Contains(lr.URL, "sso-secret") {
		t.Fatalf("authorize URL 不合契约: %s", lr.URL)
	}
	// callback（不跟随 302，抓 Set-Cookie）
	c := noRedirectClient()
	resp2, err := c.Get(ts.URL + "/v1/auth/callback?code=code-1&state=" + url.QueryEscape(lr.State))
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusFound {
		t.Fatalf("callback status=%d", resp2.StatusCode)
	}
	loc := resp2.Header.Get("Location")
	if loc != "/#/objects" {
		t.Fatalf("callback 回跳=%q", loc)
	}
	var sessCookie *http.Cookie
	for _, ck := range resp2.Cookies() {
		if ck.Name == usersSessionCookie {
			sessCookie = ck
		}
	}
	if sessCookie == nil || sessCookie.Value == "" || !sessCookie.HttpOnly {
		t.Fatalf("会话 cookie 未落（HttpOnly）: %+v", sessCookie)
	}
	// /v1/auth/status：已配置 SSO + 未登录（callback 前）→ 登录后 authenticated。
	st0, err := http.Get(ts.URL + "/v1/auth/status")
	if err != nil {
		t.Fatal(err)
	}
	var status0 map[string]any
	_ = json.NewDecoder(st0.Body).Decode(&status0)
	st0.Body.Close()
	if status0["configured"] != true || status0["authenticated"] != false {
		t.Fatalf("auth/status（未登录）=%v", status0)
	}
	// /v1/users/me：登录主体 + groups→roles 映射。
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/users/me", nil)
	req.AddCookie(sessCookie)
	resp3, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("me status=%d", resp3.StatusCode)
	}
	var me map[string]any
	_ = json.NewDecoder(resp3.Body).Decode(&me)
	if me["user"] != "user/global/friddle" || me["display"] != "friddle" || me["authSource"] != "authentik" {
		t.Fatalf("me=%v", me)
	}
	roles, _ := me["roles"].([]any)
	if len(roles) != 1 || roles[0] != "role/global/admin" {
		t.Fatalf("me roles=%v（group→role 映射未生效）", me["roles"])
	}
	if store.lastSeen["user/global/friddle"].IsZero() {
		t.Fatal("SSO 登录应 best-effort 回写 lastSeen")
	}
	reqSt1, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/auth/status", nil)
	reqSt1.AddCookie(sessCookie)
	st1, err := http.DefaultClient.Do(reqSt1)
	if err != nil {
		t.Fatal(err)
	}
	var status1 map[string]any
	_ = json.NewDecoder(st1.Body).Decode(&status1)
	st1.Body.Close()
	if status1["authenticated"] != true || status1["user"] != "user/global/friddle" {
		t.Fatalf("auth/status（已登录）=%v", status1)
	}
	// 退出：清票 + end-session URL（带会话 cookie——服务端据此删票）。
	reqOut, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/auth/logout", nil)
	reqOut.AddCookie(sessCookie)
	resp4, err := http.DefaultClient.Do(reqOut)
	if err != nil {
		t.Fatal(err)
	}
	defer resp4.Body.Close()
	var lo map[string]any
	_ = json.NewDecoder(resp4.Body).Decode(&lo)
	if lo["loggedOut"] != true || !strings.Contains(fmt.Sprint(lo["logoutUrl"]), "/end-session/") {
		t.Fatalf("logout 回执=%v", lo)
	}
	// 退出后 me=401（词形可见，不是静默成功）。
	req2, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/users/me", nil)
	req2.AddCookie(sessCookie)
	resp5, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp5.Body.Close()
	if resp5.StatusCode != http.StatusUnauthorized {
		t.Fatalf("退出后 me 应 401，实得 %d", resp5.StatusCode)
	}
}

func TestSSOConfigGapAndBadState(t *testing.T) {
	// 未装配认证源=503 词形可见。
	ts := httptest.NewServer(New(testScheme(t), nil, nil, nil, nil, nil, nil, nil, nil,
		WithUsers(usersys.New(), newFakeUsersStore(), nil, nil)))
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/v1/auth/login-url?format=json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("认证源缺席应 503，实得 %d", resp.StatusCode)
	}
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if !strings.Contains(fmt.Sprint(body["error"]), "SSO") {
		t.Fatalf("503 应带可读缺口词: %v", body)
	}
	// state 无效=400。
	ts2, _, _, _ := ssoTestServer(t)
	resp2, err := http.Get(ts2.URL + "/v1/auth/callback?code=c&state=forged&format=json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusBadRequest {
		t.Fatalf("伪造 state 应 400，实得 %d", resp2.StatusCode)
	}
}

func TestSessionSubjectInjection(t *testing.T) {
	ledger := usersys.New()
	sess, err := ledger.LoginExternal(nil, usersys.ExternalIdentity{
		Subject: "s1", Username: "friddle", Groups: []string{"fio-admin"}, Roles: []string{"role/global/admin"},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var seen string
	h := withSessionSubject(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get(SubjectHeader)
	}), ledger, nil, "")
	req := httptest.NewRequest(http.MethodPost, "/v1/apply", nil)
	req.AddCookie(&http.Cookie{Name: usersSessionCookie, Value: sess.Token})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !strings.Contains(seen, `"user":"user/global/friddle"`) || !strings.Contains(seen, `"role/global/admin"`) {
		t.Fatalf("会话主体未进 X-Core-Subject: %q", seen)
	}
	// #453 规则 8：会话认证结论覆盖客户端显式头（显式头不得架空已认证主体）。
	req2 := httptest.NewRequest(http.MethodPost, "/v1/apply", nil)
	req2.AddCookie(&http.Cookie{Name: usersSessionCookie, Value: sess.Token})
	req2.Header.Set(SubjectHeader, `{"user":"host-injected","roles":["global/admin"]}`)
	h.ServeHTTP(httptest.NewRecorder(), req2)
	if strings.Contains(seen, "host-injected") || !strings.Contains(seen, `"user":"user/global/friddle"`) {
		t.Fatalf("会话主体应覆盖显式头: %q", seen)
	}
	// 无票=不注入（匿名照判拒绝）。
	req3 := httptest.NewRequest(http.MethodPost, "/v1/apply", nil)
	h.ServeHTTP(httptest.NewRecorder(), req3)
	if seen != "" {
		t.Fatalf("无票不应注入主体: %q", seen)
	}
}
