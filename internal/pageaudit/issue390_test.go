// issue390_test.go —— #390 验收：audit chromium 认证注入 + 401 词形。
//
// 带凭据=页面渲染成功路径；无凭据=明确「审计会话缺认证凭据（401）——检查 auditAuth 配置」
// 词形（Enumerate 错误面 + Run 逐页 finding 面）。真实浏览器端到端（本机无 chrome=skip）。
package pageaudit

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func Test390BootstrapTokenCookie(t *testing.T) {
	t.Setenv(EnvAuthTokenName, "  tok-abc123  ")
	if got := BootstrapTokenCookie(); got != CoreTokenCookieName+"=tok-abc123" {
		t.Fatalf("bootstrap cookie 词形不符: %q", got)
	}
	t.Setenv(EnvAuthTokenName, "")
	if got := BootstrapTokenCookie(); got != "" {
		t.Fatalf("token 未设应返回空串: %q", got)
	}
}

func Test390AuthMissingFindingWordForm(t *testing.T) {
	f := AuthMissingFinding("#/home", "命中登录页（hash=#/login）")
	if !strings.Contains(f.What, "审计会话缺认证凭据（401）") || !strings.Contains(f.What, "auditAuth") {
		t.Fatalf("401 词形不符: %s", f.What)
	}
	if f.Severity != "P0" || f.Dimension != "auth" {
		t.Fatalf("应 P0/auth: %+v", f)
	}
}

// authGateServer 模拟 #325/#347 认证闸：core_token cookie 或 ?token= 命中即放行
// （页面 GET ?token= 命中即 Set-Cookie，同服务端口径）；否则 302 → /#/login。
func authGateServer(token string) *httptest.Server {
	var pad strings.Builder
	for i := 0; i < 70; i++ {
		pad.WriteString(fmt.Sprintf(`<span class="step-dot" data-i="%d">•</span>`, i))
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok := false
		if c, err := r.Cookie(CoreTokenCookieName); err == nil && c.Value == token {
			ok = true
		}
		if r.URL.Query().Get("token") == token {
			ok = true
			http.SetCookie(w, &http.Cookie{Name: CoreTokenCookieName, Value: token, Path: "/"})
		}
		if !ok {
			http.Redirect(w, r, "/#/login?next="+r.URL.Path, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"></head><body>
<div data-page="console"><h1>控制台主内容</h1><div class="pad">%s</div></div></body></html>`, pad.String())
	}))
}

// loginGateServer 认证闸拦下的形态：SPA 壳页（豁免路径）渲染出登录页特征
//（[data-cc-login="1"] + #/login hash）——DOM 足够多以通过就绪判据（同真实控制台）。
func loginGateServer() *httptest.Server {
	var pad strings.Builder
	for i := 0; i < 70; i++ {
		pad.WriteString(fmt.Sprintf(`<span class="login-pad" data-i="%d">•</span>`, i))
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><script>
location.replace('/#/login?next=/');</script></head><body>
<div data-cc-login="1"><section class="login-card"><h1>登录</h1><div class="small faint">全站需登录后访问。</div></section>
<div class="pad">%s</div></div></body></html>`, pad.String())
	}))
}

func Test390WithCredentialRenders(t *testing.T) {
	if _, err := FindChrome(); err != nil {
		t.Skip("本机无 chrome，跳过浏览器端到端回归:", err)
	}
	const tok = "audit-tok-390"
	srv := authGateServer(tok)
	defer srv.Close()
	res, err := Run(context.Background(), Input{
		BaseURL:     srv.URL,
		Routes:      []string{"#/home"},
		AuthCookie:  CoreTokenCookieName + "=" + tok,
		WaitMs:      300,
		NoVLM:       true,
		EvidenceDir: t.TempDir(),
		ReportName:  "verify-report-issue390-authed",
		Run:         390,
	}, Deps{})
	if err != nil {
		t.Fatalf("带凭据审计失败: %v", err)
	}
	// NoVLM 模式下干净页 verdict=evidence_missing——「渲染成功」判据：无任何 finding
	//（无 auth 401、无 empty-state 白屏），页面内容已渲染。
	if res.Pages != 1 || res.Fail != 0 || len(res.Findings) != 0 {
		t.Fatalf("带凭据应渲染成功（1 页零 finding），实得 pages=%d fail=%d findings=%+v", res.Pages, res.Fail, res.Findings)
	}
}

func Test390WithoutCredentialReports401WordForm(t *testing.T) {
	if _, err := FindChrome(); err != nil {
		t.Skip("本机无 chrome，跳过浏览器端到端回归:", err)
	}
	srv := loginGateServer()
	defer srv.Close()

	// Run 逐页面：登录页命中 → auth P0 finding，词形含「401」与「auditAuth」。
	res, err := Run(context.Background(), Input{
		BaseURL:     srv.URL,
		Routes:      []string{"#/home"},
		WaitMs:      300,
		NoVLM:       true,
		EvidenceDir: t.TempDir(),
		ReportName:  "verify-report-issue390-anon",
		Run:         390,
	}, Deps{})
	if err != nil {
		t.Fatalf("匿名审计不应整场失败（应落 finding）: %v", err)
	}
	if res.Fail != 1 {
		t.Fatalf("匿名应判负 1 页，实得 fail=%d findings=%+v", res.Fail, res.Findings)
	}
	if len(res.Findings) != 1 || res.Findings[0].Dimension != "auth" ||
		!strings.Contains(res.Findings[0].What, "审计会话缺认证凭据（401）") {
		t.Fatalf("应报 auth/401 词形: %+v", res.Findings)
	}

	// Enumerate 面：显式 401 词形错误（不再落「路由清单为空」歧义）。
	_, err = Enumerate(context.Background(), Input{
		BaseURL: srv.URL, Crawl: true, WaitMs: 300,
	}, Deps{})
	if err == nil || !strings.Contains(err.Error(), "审计会话缺认证凭据（401）") || !strings.Contains(err.Error(), "auditAuth") {
		t.Fatalf("enumerate 应报 401 词形: %v", err)
	}
}

func Test390SetCookieSecureFollowsScheme(t *testing.T) {
	if _, err := FindChrome(); err != nil {
		t.Skip("本机无 chrome，跳过浏览器端到端回归:", err)
	}
	b, err := Launch(context.Background(), LaunchOptions{Width: 800, Height: 600})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	defer b.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv := authGateServer("x")
	defer srv.Close()
	if err := b.SetCookie(ctx, CoreTokenCookieName+"=x", srv.URL); err != nil {
		t.Fatalf("http URL 注入 cookie 应成功（secure 按 scheme 判）: %v", err)
	}
	// HttpOnly cookie JS 不可读——以服务端闸放行（未 302 登录页、渲染主内容）为发送判据。
	if err := b.Navigate(ctx, srv.URL+"/", 200*time.Millisecond); err != nil {
		t.Fatalf("导航失败: %v", err)
	}
	var body string
	if err := b.EvalJSON(ctx, "document.body.innerText", &body); err != nil || !strings.Contains(body, "控制台主内容") {
		t.Fatalf("注入 cookie 未生效（被闸拦到登录页）: %q err=%v", body, err)
	}
}
