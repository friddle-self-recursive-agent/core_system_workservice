// usersysso_test.go —— #254 连接器四 op 机械回归：login-url（PKCE/state）、exchange
// （引用式 client_secret + code_verifier）、whoami、logout、Probe 可达性。
package usersysso

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func fakeIdP(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/application/o/token/", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("client_secret") != "s3cret" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_client"})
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
			"sub": "s1", "preferred_username": "friddle", "email": "f@example.com",
			"groups": []string{"fio-admin"},
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func connectorWith(t *testing.T, srvURL string) *Connector {
	t.Helper()
	t.Setenv("AUTHENTIK_CLIENT_SECRET", "s3cret")
	c := New(nil)
	raw, _ := json.Marshal(Config{
		Issuer: srvURL, ClientID: "cid", ClientSecretRef: "env:AUTHENTIK_CLIENT_SECRET",
		RedirectURI: "https://fio.example/v1/auth/callback", AppSlug: "core-console",
		GroupRoles: map[string]string{"fio-admin": "role/global/admin"},
	})
	if err := c.ApplyConfig(raw); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	return c
}

func TestConnectorFourOps(t *testing.T) {
	srv := fakeIdP(t)
	c := connectorWith(t, srv.URL)
	if got := strings.Join(c.Ops(), ","); got != "login-url,exchange,whoami,logout" {
		t.Fatalf("Ops=%s", got)
	}
	// login-url：state/PKCE 在 URL，secret 不在。
	raw, err := c.Invoke(context.Background(), "login-url", []byte(`{"redirectAfter":"/#/objects"}`))
	if err != nil {
		t.Fatalf("login-url: %v", err)
	}
	var lr struct {
		URL   string `json:"url"`
		State string `json:"state"`
	}
	if err := json.Unmarshal(raw, &lr); err != nil || lr.URL == "" || lr.State == "" {
		t.Fatalf("login-url 回执=%s err=%v", raw, err)
	}
	u, _ := url.Parse(lr.URL)
	if u.Query().Get("code_challenge_method") != "S256" || strings.Contains(lr.URL, "s3cret") {
		t.Fatalf("login-url 不合契约: %s", lr.URL)
	}
	// exchange：code+state → 主体与角色。
	raw, err = c.Invoke(context.Background(), "exchange", []byte(`{"code":"c1","state":"`+lr.State+`"}`))
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	var er struct {
		Identity struct {
			Username string   `json:"username"`
			Roles    []string `json:"roles"`
		} `json:"identity"`
		RedirectAfter string `json:"redirectAfter"`
	}
	if err := json.Unmarshal(raw, &er); err != nil {
		t.Fatalf("exchange 回执不可解析: %s", raw)
	}
	if er.Identity.Username != "friddle" || len(er.Identity.Roles) != 1 || er.RedirectAfter != "/#/objects" {
		t.Fatalf("exchange 回执=%+v", er)
	}
	if strings.Contains(string(raw), "s3cret") || strings.Contains(string(raw), "at-1") {
		t.Fatal("回执不得携带凭据/上游 token")
	}
	// whoami。
	raw, err = c.Invoke(context.Background(), "whoami", []byte(`{"accessToken":"at-1"}`))
	if err != nil {
		t.Fatalf("whoami: %v", err)
	}
	if !strings.Contains(string(raw), `"friddle"`) {
		t.Fatalf("whoami 回执=%s", raw)
	}
	// logout：end-session URL。
	raw, err = c.Invoke(context.Background(), "logout", []byte(`{"postLogout":"/#/home"}`))
	if err != nil {
		t.Fatalf("logout: %v", err)
	}
	var lo struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal(raw, &lo)
	if !strings.Contains(lo.URL, "/application/o/core-console/end-session/") {
		t.Fatalf("logout URL=%q", lo.URL)
	}
	// 未知 op 显式失败。
	if _, err := c.Invoke(context.Background(), "pigeon", nil); err == nil {
		t.Fatal("未知 op 应报错")
	}
}

func TestConnectorConfigGateAndProbe(t *testing.T) {
	srv := fakeIdP(t)
	c := connectorWith(t, srv.URL)
	if err := c.Probe(context.Background()); err != nil {
		t.Fatalf("Probe: %v", err)
	}
	// 明文 secret=Invoke 时显式拒绝（ApplyConfig 收声明，执行前校验）。
	raw, _ := json.Marshal(Config{Issuer: srv.URL, ClientID: "c", ClientSecretRef: "plain-secret", RedirectURI: "https://x/cb"})
	if err := c.ApplyConfig(raw); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	if _, err := c.Invoke(context.Background(), "login-url", nil); err == nil || !strings.Contains(err.Error(), "明文") {
		t.Fatalf("明文 secret 应显式拒绝: %v", err)
	}
	// 空配置=缺口可见（不猜测端点）。
	c2 := New(nil)
	if _, err := c2.Invoke(context.Background(), "login-url", nil); err == nil {
		t.Fatal("空配置 login-url 应显式失败")
	}
}
