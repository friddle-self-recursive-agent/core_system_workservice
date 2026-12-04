// middleware_auth_test.go —— T-SEC-01 鉴权中间件与首次授权记忆测试。
package apiserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// authTestServer 带 env token 的最小查询面（写面全 405（applier nil）——405 在 401 之后，
// 未认证先 401 拦截；认证后到达 handler 的 405 即中间件放行的证据词形）。
func authTestServer(t *testing.T, token string, opts ...Option) *httptest.Server {
	t.Helper()
	sch, err := scheme.Load([]byte(fixture))
	if err != nil {
		t.Fatalf("载入 fixture 失败: %v", err)
	}
	return httptest.NewServer(New(sch, nil, nil, nil, nil, nil, nil, nil, nil,
		append([]Option{WithAuthToken(token)}, opts...)...))
}

func TestAuthWriteWithoutToken401(t *testing.T) {
	s := authTestServer(t, "sekrit")
	defer s.Close()
	res, err := http.Post(s.URL+"/v1/apply", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未带 token 写面应 401，got %d", res.StatusCode)
	}
	var body map[string]any
	_ = json.NewDecoder(res.Body).Decode(&body)
	if body["error"] != "unauthorized" {
		t.Fatalf("401 词形 error=unauthorized，got %v", body)
	}
	if !strings.Contains(body["hint"].(string), "Bearer") {
		t.Fatalf("401 hint 应提示 Bearer/?token=，got %v", body["hint"])
	}
}

func TestAuthBearerAndCookiePass(t *testing.T) {
	s := authTestServer(t, "sekrit")
	defer s.Close()
	// Bearer 头通道：认证后到达 handler（applier nil → 405「写面未开启」=放行证据）。
	req, _ := http.NewRequest(http.MethodPost, s.URL+"/v1/apply", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer sekrit")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		t.Fatalf("Bearer token 应放行，got 401")
	}
	// cookie 通道。
	req2, _ := http.NewRequest(http.MethodPost, s.URL+"/v1/apply", strings.NewReader("{}"))
	req2.AddCookie(&http.Cookie{Name: CoreTokenCookie, Value: "sekrit"})
	res2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	res2.Body.Close()
	if res2.StatusCode == http.StatusUnauthorized {
		t.Fatalf("cookie token 应放行，got 401")
	}
}

func TestAuthTokenQuerySetsCookie(t *testing.T) {
	s := authTestServer(t, "sekrit")
	defer s.Close()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// 任意 GET ?token= 命中 → Set-Cookie（HttpOnly+SameSite=Lax+path=/）。
	res, err := client.Get(s.URL + "/healthz?token=sekrit")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	res.Body.Close()
	var found *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == CoreTokenCookie {
			found = c
		}
	}
	if found == nil {
		t.Fatalf("?token= 命中应 Set-Cookie core_token")
	}
	if !found.HttpOnly || found.SameSite != http.SameSiteLaxMode || found.Path != "/" {
		t.Fatalf("cookie 属性应为 HttpOnly+Lax+path=/，got %+v", found)
	}
	// 错 token 不落 cookie。
	res2, err := client.Get(s.URL + "/healthz?token=wrong")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	res2.Body.Close()
	for _, c := range res2.Cookies() {
		if c.Name == CoreTokenCookie {
			t.Fatalf("错 token 不应落 cookie")
		}
	}
}

func TestAuthSecretsGetLocked(t *testing.T) {
	s := authTestServer(t, "sekrit")
	defer s.Close()
	// 秘密清单读面最严：无 token → 401（即便存储缺席也不放行到 503）。
	res, err := http.Get(s.URL + "/v1/secrets")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /v1/secrets 无 token 应 401，got %d", res.StatusCode)
	}
	// 带 cookie → 放行到 handler（secrets nil → 503 防御面=中间件已放行）。
	req, _ := http.NewRequest(http.MethodGet, s.URL+"/v1/secrets", nil)
	req.AddCookie(&http.Cookie{Name: CoreTokenCookie, Value: "sekrit"})
	res2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	res2.Body.Close()
	if res2.StatusCode == http.StatusUnauthorized {
		t.Fatalf("带 token 的秘密读面应放行（503=面缺席词形），got 401")
	}
}

func TestAuthDisabledPassthrough(t *testing.T) {
	// token 空=鉴权关闭：写面走原路径（applier nil → 405），零 401。
	s := authTestServer(t, "")
	defer s.Close()
	res, err := http.Post(s.URL+"/v1/apply", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		t.Fatalf("鉴权关闭模式不应 401")
	}
}

func TestGrantStoreRememberAndStale(t *testing.T) {
	s := NewGrantStore("")
	if remembered, _ := s.Check("wf-a", "workflow:approve", 3); remembered {
		t.Fatalf("未授权键不应 remembered")
	}
	s.Grant("wf-a", "workflow:approve", 3, "op")
	if remembered, _ := s.Check("wf-a", "workflow:approve", 3); !remembered {
		t.Fatalf("同 rv 应 remembered")
	}
	remembered, hit := s.Check("wf-a", "workflow:approve", 4)
	if remembered || hit == nil {
		t.Fatalf("rv 漂移应 stale（remembered=false 且回显命中行）")
	}
	if s.Revoke("wf-a", "workflow:approve") != 1 {
		t.Fatalf("revoke 应撤销 1 行")
	}
	if remembered, _ := s.Check("wf-a", "workflow:approve", 4); remembered {
		t.Fatalf("撤销后不应 remembered")
	}
}

func TestGrantStorePersistRoundtrip(t *testing.T) {
	dir := t.TempDir()
	file := dir + "/grants.json"
	s := NewGrantStore(file)
	s.Grant("wf-b", "danger:exec", 7, "op")
	s2 := NewGrantStore(file)
	if remembered, _ := s2.Check("wf-b", "danger:exec", 7); !remembered {
		t.Fatalf("重启（重装载）后应 remembered")
	}
}

func TestAuthorizationsAPI(t *testing.T) {
	store := NewGrantStore("")
	s := authTestServer(t, "sekrit", WithAuthorizationGrants(store))
	defer s.Close()
	hdr := func(r *http.Request) { r.Header.Set("Authorization", "Bearer sekrit") }
	post := func(path, body string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, s.URL+path, strings.NewReader(body))
		hdr(req)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		return res
	}
	// check 未授权。
	res := post("/v1/authorizations/check", `{"workflow":"wf-x","action":"a1","workflowRv":1}`)
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	res.Body.Close()
	if out["remembered"] != false {
		t.Fatalf("未授权 check 应 remembered=false，got %v", out)
	}
	// grant。
	res = post("/v1/authorizations/grant", `{"workflow":"wf-x","action":"a1","workflowRv":1,"grantedBy":"op"}`)
	_ = json.NewDecoder(res.Body).Decode(&out)
	res.Body.Close()
	if out["granted"] != true {
		t.Fatalf("grant 应 granted=true，got %v", out)
	}
	// check 命中。
	res = post("/v1/authorizations/check", `{"workflow":"wf-x","action":"a1","workflowRv":1}`)
	_ = json.NewDecoder(res.Body).Decode(&out)
	res.Body.Close()
	if out["remembered"] != true {
		t.Fatalf("授权后 check 应 remembered=true，got %v", out)
	}
	// rv 漂移 → stale。
	res = post("/v1/authorizations/check", `{"workflow":"wf-x","action":"a1","workflowRv":2}`)
	_ = json.NewDecoder(res.Body).Decode(&out)
	res.Body.Close()
	if out["remembered"] != false || out["stale"] != true {
		t.Fatalf("rv 漂移应 remembered=false stale=true，got %v", out)
	}
	// revoke。
	req, _ := http.NewRequest(http.MethodDelete, s.URL+"/v1/authorizations/revoke",
		strings.NewReader(`{"workflow":"wf-x"}`))
	hdr(req)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("revoke: %v", err)
	}
	_ = json.NewDecoder(res.Body).Decode(&out)
	res.Body.Close()
	if out["revoked"].(float64) < 1 {
		t.Fatalf("revoke 应撤销 ≥1 行，got %v", out)
	}
}
