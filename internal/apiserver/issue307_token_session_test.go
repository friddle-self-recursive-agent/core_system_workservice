// issue307_token_session_test.go —— #307 token 登录态消费链路收口锚测：
// ① POST /v1/users/login 在 usersys 未声明凭据时认内置 env-token（直通=Set-Cookie core_token）；
// ② GET /v1/users/me 凭 core_token cookie 投影 env-token 会话主体（右上角登录态可显）；
// ③ GET /v1/auth/status 出 tokenAuth/tokenAuthed 词形（前端分辨「token 被消费」与「免鉴权部署」）；
// ④ token 会话写面准入（cookie 过闸——不再 401「会话未登录」）。
package apiserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
)

func issue307Server(t *testing.T, token string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(New(testScheme(t), nil, nil, nil, nil, nil, nil, nil, nil,
		WithAuthToken(token),
		WithUsers(usersys.New(), newFakeUsersStore(), nil, nil)))
}

func issue307Login(t *testing.T, srv *httptest.Server, cred string) *http.Response {
	t.Helper()
	resp, err := http.Post(srv.URL+"/v1/users/login", "application/json",
		strings.NewReader(`{"user":"user/global/builtin-user","cred":`+jsonMarshal(cred)+`}`))
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	return resp
}

func jsonMarshal(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func cookieNamed(resp *http.Response, name string) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func Test307UsersLoginAcceptsEnvToken(t *testing.T) {
	srv := issue307Server(t, "sekrit")
	defer srv.Close()
	resp := issue307Login(t, srv, "sekrit")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("env-token 直通应 200，got %d", resp.StatusCode)
	}
	if c := cookieNamed(resp, CoreTokenCookie); c == nil || c.Value != "sekrit" {
		t.Fatalf("应 Set-Cookie core_token=sekrit，got %+v", c)
	}
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if out["user"] != EnvTokenSubject {
		t.Fatalf("主体应为 %s，got %v", EnvTokenSubject, out["user"])
	}
	// 错 token：usersys 未声明凭据=503（不冒充成功）。
	bad := issue307Login(t, srv, "wrong")
	defer bad.Body.Close()
	if bad.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("错 token 应 503（ErrNoCredentials 原词），got %d", bad.StatusCode)
	}
}

func Test307UsersLoginTokenDisabledStays503(t *testing.T) {
	srv := httptest.NewServer(New(testScheme(t), nil, nil, nil, nil, nil, nil, nil, nil,
		WithUsers(usersys.New(), newFakeUsersStore(), nil, nil)))
	defer srv.Close()
	resp := issue307Login(t, srv, "sekrit")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("token 鉴权关断部署：直通不应开启，应 503，got %d", resp.StatusCode)
	}
}

func Test307UsersMeConsumesTokenCookie(t *testing.T) {
	srv := issue307Server(t, "sekrit")
	defer srv.Close()
	login := issue307Login(t, srv, "sekrit")
	c := cookieNamed(login, CoreTokenCookie)
	login.Body.Close()
	if c == nil {
		t.Fatalf("前置：登录应落 core_token")
	}
	req, _ := http.NewRequest("GET", srv.URL+"/v1/users/me", nil)
	req.AddCookie(c)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("users/me 应认 token 会话（200），got %d", resp.StatusCode)
	}
	var acct map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&acct)
	if acct["user"] != EnvTokenSubject || acct["authSource"] != "env-token" {
		t.Fatalf("token 会话主体词形不符: %v", acct)
	}
	// 无 cookie=仍 401（不冒充已登录）。
	bare, err := http.Get(srv.URL + "/v1/users/me")
	if err != nil {
		t.Fatal(err)
	}
	bare.Body.Close()
	if bare.StatusCode != http.StatusUnauthorized {
		t.Fatalf("无凭据 users/me 应 401，got %d", bare.StatusCode)
	}
}

func Test307AuthStatusTokenWords(t *testing.T) {
	srv := issue307Server(t, "sekrit")
	defer srv.Close()
	login := issue307Login(t, srv, "sekrit")
	c := cookieNamed(login, CoreTokenCookie)
	login.Body.Close()
	req, _ := http.NewRequest("GET", srv.URL+"/v1/auth/status", nil)
	req.AddCookie(c)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var st map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&st)
	if st["tokenAuth"] != true || st["tokenAuthed"] != true {
		t.Fatalf("token 会话 status 应 tokenAuth=true tokenAuthed=true，got %v", st)
	}
	// 无凭据：tokenAuth=true 但 tokenAuthed 缺席。
	bare, err := http.Get(srv.URL + "/v1/auth/status")
	if err != nil {
		t.Fatal(err)
	}
	defer bare.Body.Close()
	var st2 map[string]any
	_ = json.NewDecoder(bare.Body).Decode(&st2)
	if st2["tokenAuth"] != true || st2["tokenAuthed"] == true {
		t.Fatalf("无凭据 status 应 tokenAuth=true tokenAuthed 缺席，got %v", st2)
	}
	// 免鉴权部署：tokenAuth=false。
	free := httptest.NewServer(New(testScheme(t), nil, nil, nil, nil, nil, nil, nil, nil,
		WithUsers(usersys.New(), newFakeUsersStore(), nil, nil)))
	defer free.Close()
	resp3, err := http.Get(free.URL + "/v1/auth/status")
	if err != nil {
		t.Fatal(err)
	}
	defer resp3.Body.Close()
	var st3 map[string]any
	_ = json.NewDecoder(resp3.Body).Decode(&st3)
	if st3["tokenAuth"] != false {
		t.Fatalf("免鉴权部署 status 应 tokenAuth=false，got %v", st3)
	}
}

func Test307TokenSessionWriteAdmission(t *testing.T) {
	srv := issue307Server(t, "sekrit")
	defer srv.Close()
	login := issue307Login(t, srv, "sekrit")
	c := cookieNamed(login, CoreTokenCookie)
	login.Body.Close()
	// 写面带 cookie：过 401 闸（后续 handler 的 4xx 校验词形=放行证据——同 middleware 测试口径）。
	req, _ := http.NewRequest("POST", srv.URL+"/v1/apply", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(c)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		t.Fatalf("token 会话写面不应 401（写权准入——#283 同源）")
	}
}
