// issue325_login_gate_test.go —— #325 全站登录闸验收锚测：
// ① 豁免清单集中声明+锁定（新增静态前缀不漏——白屏是硬红线）；
// ② 未登录 HTML 导航 302 → /#/login?next=、API 读面 401 JSON（读写闸一致）；
// ③ 三路登录（token/账号密码/SSO）成功后回跳 next / 会话过闸；
// ④ 登录页端到端防白屏：拉壳页 HTML → 解析引用的 /static chunk → 全部 200。
package apiserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
)

func issue325Server(t *testing.T, token string, opts ...Option) *httptest.Server {
	t.Helper()
	return httptest.NewServer(New(testScheme(t), nil, nil, nil, nil, nil, nil, nil, nil,
		append([]Option{WithAuthToken(token),
			WithUsers(usersys.New(), newFakeUsersStore(), nil, nil)}, opts...)...))
}

// noRedirect 不跟随 302（导航闸词形断言用）。
func noRedirect325() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// Test325ExemptionListLocked 豁免清单锁定：硬红线词必须常驻清单（删掉即红——新增静态前缀
// 必须补清单），且逐条行为可观察（未登录命中豁免面 ≠ 302/401）。
func Test325ExemptionListLocked(t *testing.T) {
	mustContain := []string{"/static/", "/healthz", "/", "/console", "/v1/auth/status", "/v1/auth/login", "/v1/auth/callback", "/v1/auth/login-url"}
	for _, m := range mustContain {
		found := false
		for _, e := range authPublicExemptions {
			if e == m {
				found = true
			}
		}
		if !found {
			t.Fatalf("豁免清单缺硬红线词条 %q（白屏/登录死锁风险）: %v", m, authPublicExemptions)
		}
	}
	// 前缀词形单测：/static/* 全前缀豁免（新增静态 chunk 不漏——无需改清单）。
	for _, p := range []string{"/static/boot.abc12345.js", "/static/console.css", "/static/chunk-x.DEADBEEF.js.map"} {
		if !navigationExempt(p) {
			t.Fatalf("静态前缀 %q 应豁免", p)
		}
	}
	if navigationExempt("/staticx/evil") || navigationExempt("/v1/secrets") || navigationExempt("/v1/snapshot") {
		t.Fatalf("非豁免面被误豁免（前缀越界/读面漏闸）")
	}
}

// Test325UnauthenticatedNavigationRedirect 未登录导航面：HTML GET → 302 /#/login?next=；
// 免鉴权部署（token 空）零翻转——既有裸奔部署不被本次改动打懵。
func Test325UnauthenticatedNavigationRedirect(t *testing.T) {
	srv := issue325Server(t, "sekrit")
	defer srv.Close()
	c := noRedirect325()
	resp, err := c.Get(srv.URL + "/objects?scope=global")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("未登录 HTML 导航应 302 登录页，got %d", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if !strings.HasPrefix(loc, "/#/login?next=") {
		t.Fatalf("302 词形应为 /#/login?next=<path>，got %q", loc)
	}
	nv, _ := url.QueryUnescape(strings.TrimPrefix(loc, "/#/login?next="))
	if nv != "/objects?scope=global" {
		t.Fatalf("next 应携带原路径与查询参（token 通道剔除），got %q", nv)
	}
	// 免鉴权部署：闸关闭，导航面原样（catch-all 404 词=零 302/零 401）。
	free := issue325Server(t, "")
	defer free.Close()
	resp2, err := noRedirect325().Get(free.URL + "/objects")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode == http.StatusFound || resp2.StatusCode == http.StatusUnauthorized {
		t.Fatalf("免鉴权部署不应有闸词形，got %d", resp2.StatusCode)
	}
}

// Test325ReadFaceGatedConsistentWithWrite 验收③：读面与写面闸一致——未登录 API 读面
// 401 JSON（同写面词形），不存在「能看不能操作」半开态；已登录读面放行。
func Test325ReadFaceGatedConsistentWithWrite(t *testing.T) {
	srv := issue325Server(t, "sekrit")
	defer srv.Close()
	for _, p := range []string{"/v1/secrets", "/v1/snapshot", "/v1/users/me"} {
		resp, err := http.Get(srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusUnauthorized {
			resp.Body.Close()
			t.Fatalf("未登录读面 %s 应与写面同闸 401，got %d", p, resp.StatusCode)
		}
		var body map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if body["error"] != "unauthorized" {
			t.Fatalf("读面 401 词形应与写面一致 error=unauthorized，got %v", body)
		}
	}
	// 登录后读面放行（token cookie 过闸——到达 handler 的面缺席词=放行证据）。
	login := issue307Login(t, srv, "sekrit")
	c := cookieNamed(login, CoreTokenCookie)
	login.Body.Close()
	if c == nil {
		t.Fatal("前置：token 登录应落 core_token")
	}
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/snapshot", nil)
	req.AddCookie(c)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		t.Fatalf("已登录读面不应 401")
	}
}

// Test325PasswordLoginChain 验收②账号密码路：users 存储密码面（LoginRefs secret 恒时比对，
// 不发明新存储）→ usersys 会话 cookie → 会话过闸（读/写同票）。
func Test325PasswordLoginChain(t *testing.T) {
	refs := func(user string) usersys.Expectation {
		if user == "user/global/alice" {
			return usersys.Expectation{Values: [][]string{{"pw-secret"}}}
		}
		return usersys.Expectation{}
	}
	srv := issue325Server(t, "sekrit", WithUsers(usersys.New(), newFakeUsersStore(), refs, nil))
	defer srv.Close()
	// 密码正确：签发 usersys 会话。
	resp, err := http.Post(srv.URL+"/v1/users/login", "application/json",
		strings.NewReader(`{"user":"user/global/alice","cred":"pw-secret"}`))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("账号密码登录应 200，got %d", resp.StatusCode)
	}
	sess := cookieNamed(resp, usersSessionCookie)
	resp.Body.Close()
	if sess == nil || !sess.HttpOnly {
		t.Fatalf("账号密码登录应落 HttpOnly 会话 cookie，got %+v", sess)
	}
	// 会话过闸：读面（含最严秘密面）不再 401。
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/secrets", nil)
	req.AddCookie(sess)
	r2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r2.Body.Close()
	if r2.StatusCode == http.StatusUnauthorized {
		t.Fatalf("账号密码会话应过闸（读面 401=半开态）")
	}
	// 密码错误：401 词形（前端据此显「账号或密码不匹配」）。
	bad, err := http.Post(srv.URL+"/v1/users/login", "application/json",
		strings.NewReader(`{"user":"user/global/alice","cred":"wrong"}`))
	if err != nil {
		t.Fatal(err)
	}
	bad.Body.Close()
	if bad.StatusCode != http.StatusUnauthorized {
		t.Fatalf("错密码应 401，got %d", bad.StatusCode)
	}
	// 无用户部署（refs 全空）：503 诚实缺席——登录页密码入口据此显「未设置用户，先用 token」。
	none, err := http.Post(srv.URL+"/v1/users/login", "application/json",
		strings.NewReader(`{"user":"user/global/nobody","cred":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	none.Body.Close()
	if none.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("未声明凭据用户应 503（诚实缺席词形），got %d", none.StatusCode)
	}
}

// Test325SSOLoginGateExemptAndNext 验收②SSO 路：跳转入口/回调路由豁免闸（回调天然无票），
// 回调换会话后按 redirectAfter（next）302 回跳 + 会话 cookie 过闸。
func Test325SSOLoginGateExemptAndNext(t *testing.T) {
	ts, _, _, _ := ssoTestServer(t)
	defer ts.Close()
	// 未登录可达（豁免证据：SSO 未配 token 闸时到达 handler 的 200/503 词形，绝不 302/401）。
	lr, err := noRedirect325().Get(ts.URL + "/v1/auth/login-url?format=json&redirectAfter=/%23/objects")
	if err != nil {
		t.Fatal(err)
	}
	if lr.StatusCode == http.StatusFound || lr.StatusCode == http.StatusUnauthorized {
		lr.Body.Close()
		t.Fatalf("SSO 跳转入口应豁免登录闸，got %d", lr.StatusCode)
	}
	var out struct {
		URL   string `json:"url"`
		State string `json:"state"`
	}
	_ = json.NewDecoder(lr.Body).Decode(&out)
	lr.Body.Close()
	if out.State == "" {
		t.Fatalf("login-url 回执=%+v", out)
	}
	// 回调换会话：302 回跳 redirectAfter + Set-Cookie。
	cb, err := noRedirect325().Get(ts.URL + "/v1/auth/callback?code=code-1&state=" + url.QueryEscape(out.State))
	if err != nil {
		t.Fatal(err)
	}
	defer cb.Body.Close()
	if cb.StatusCode != http.StatusFound || cb.Header.Get("Location") != "/#/objects" {
		t.Fatalf("SSO 回调应 302 回跳 next，got %d %q", cb.StatusCode, cb.Header.Get("Location"))
	}
	var sess *http.Cookie
	for _, ck := range cb.Cookies() {
		if ck.Name == usersSessionCookie {
			sess = ck
		}
	}
	if sess == nil {
		t.Fatal("SSO 回调应落会话 cookie")
	}
	// 会话过闸：读面放行。
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/snapshot", nil)
	req.AddCookie(sess)
	r2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r2.Body.Close()
	if r2.StatusCode == http.StatusUnauthorized {
		t.Fatalf("SSO 会话应过闸")
	}
}

// Test325LoginShellChunksAll200 验收①+④ 登录页端到端防白屏：拉壳页 HTML（登录页 hash
// 路由的宿主文档）→ 解析其引用的全部 /static chunk → 未登录逐个 GET 全 200。
// /static 豁免若被删，本测即红（白屏硬红线）。
func Test325LoginShellChunksAll200(t *testing.T) {
	dist := "../../web/dist"
	if st, err := os.Stat(dist); err != nil || !st.IsDir() {
		t.Skip("web/dist 缺席（未构建）——构建后重跑")
	}
	t.Setenv("CORED_WEB_DIST", dist)
	srv := issue325Server(t, "sekrit")
	defer srv.Close()
	shell, err := http.Get(srv.URL + "/console")
	if err != nil {
		t.Fatal(err)
	}
	if shell.StatusCode != http.StatusOK {
		shell.Body.Close()
		t.Fatalf("未登录登录页壳（/console）应 200 豁免直出，got %d（302=白屏闸词形）", shell.StatusCode)
	}
	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 1024)
	for {
		n, e := shell.Body.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if e != nil {
			break
		}
	}
	shell.Body.Close()
	html := string(buf)
	if !strings.Contains(html, "data-cc-login") && !strings.Contains(html, "id=\"app\"") {
		t.Fatalf("壳页词形不符: %.120s", html)
	}
	refRe := regexp.MustCompile(`/static/[A-Za-z0-9._-]+`)
	refs := map[string]bool{}
	for _, m := range refRe.FindAllString(html, -1) {
		refs[m] = true
	}
	if len(refs) == 0 {
		t.Fatal("壳页未引用任何 /static chunk——解析词形失效")
	}
	for ref := range refs {
		resp, err := http.Get(srv.URL + ref)
		if err != nil {
			t.Fatalf("chunk %s: %v", ref, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("登录页引用的 chunk %s 未登录应 200（非 200=白屏硬红线），got %d", ref, resp.StatusCode)
		}
	}
}
