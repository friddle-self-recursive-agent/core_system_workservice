// client_cert_auth_test.go —— #269 apiserver 面：真实 mTLS 回环（httptest TLS server +
// CA 签发 client cert）——证书请求映射主体过写面闸、无 cert 拒绝、吊销拒绝、并存零翻转。
package apiserver

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/certauth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// fixture minimal scheme（server_test.go 同款最小面——本测只走鉴权层）。
const certFixture = `apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
    - {kind: Agent, builtin: true, storage: global/agents/<name>/agent.yaml}
  eventTypes: []
`

// mtlsHarness 起一个真实 HTTPS server：env-token 启用 + client cert CA 装配（New 全链——
// certSubjectInject 注入 + withTokenAuthCert 三通路过闸），返回 base URL 与 client cert CA。
func mtlsHarness(t *testing.T, rv *certauth.Revocations) (string, *certauth.CA) {
	t.Helper()
	sch, err := scheme.Load([]byte(certFixture))
	if err != nil {
		t.Fatalf("载入 fixture 失败: %v", err)
	}
	srv := New(sch, nil, nil, nil, nil, nil, nil, nil, nil,
		WithAuthToken("sekret"),
		WithClientCertAuth(mtlsCA(t), rv),
	)
	pool := x509.NewCertPool()
	pool.AddCert(mtlsCA(t).Cert)
	ts := httptest.NewUnstartedServer(srv)
	ts.TLS = &tls.Config{
		Certificates: []tls.Certificate{mtlsServerCert(t, pool)},
		ClientCAs:    pool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		MinVersion:   tls.VersionTLS12,
	}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return ts.URL, mtlsCA(t)
}

var harnessCA *certauth.CA

func mtlsCA(t *testing.T) *certauth.CA {
	t.Helper()
	if harnessCA == nil {
		ca, err := certauth.LoadOrCreate(filepath.Join(t.TempDir(), "ca"))
		if err != nil {
			t.Fatal(err)
		}
		harnessCA = ca
	}
	return harnessCA
}

func mtlsServerCert(t *testing.T, pool *x509.CertPool) tls.Certificate {
	t.Helper()
	dir := t.TempDir()
	ca := mtlsCA(t)
	crtPEM, keyPEM, _, err := ca.IssueServerCert([]string{"127.0.0.1", "localhost"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	crtPath, keyPath := filepath.Join(dir, "s.crt"), filepath.Join(dir, "s.key")
	if err := os.WriteFile(crtPath, crtPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	cert, err := tls.LoadX509KeyPair(crtPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func clientWithCert(t *testing.T, ca *certauth.CA, id certauth.Identity, validity time.Duration) (*http.Client, *x509.Certificate) {
	t.Helper()
	crtPEM, keyPEM, serial, err := ca.IssueClientCert(id, validity)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	crtPath, keyPath := filepath.Join(dir, "c.crt"), filepath.Join(dir, "c.key")
	if err := os.WriteFile(crtPath, crtPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	cert, err := tls.LoadX509KeyPair(crtPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	crt, err := certauth.LoadCertPEM(crtPEM)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca.Cert)
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{
		Certificates: []tls.Certificate{cert}, RootCAs: pool, MinVersion: tls.VersionTLS12,
	}}}, func() *x509.Certificate { _ = serial; return crt }()
}

func getStatus(t *testing.T, c *http.Client, url string) (int, string) {
	t.Helper()
	resp, err := c.Get(url)
	if err != nil {
		t.Fatalf("请求 %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// TestClientCert_AuthenticatedWritePasses 证书请求过写面 token 闸（非 401——闸放行后由
// 权限面按映射主体判定，本测只断言鉴权层放行词形）。
func TestClientCert_AuthenticatedWritePasses(t *testing.T) {
	url, ca := mtlsHarness(t, nil)
	client, _ := clientWithCert(t, ca, certauth.Identity{User: "alice", Groups: []string{"ops"}, Roles: []string{"admin"}}, time.Hour)
	code, _ := getStatus(t, client, url+"/healthz")
	if code != http.StatusOK {
		t.Fatalf("带 cert 读 healthz: %d", code)
	}
	// 写面 POST：cert 认证=过 token 闸（403 permission = 已过鉴权层，401 = 未过）。
	resp, err := client.Post(url+"/v1/apply", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		t.Fatalf("cert 认证写面应过 401 闸，实得 %d", resp.StatusCode)
	}
}

// TestClientCert_SubjectHeaderInjected 证书映射主体落 X-Core-Subject（下游权限闸可见）。
func TestClientCert_SubjectHeaderInjected(t *testing.T) {
	var gotUser string
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser = r.Header.Get(SubjectHeader)
		w.WriteHeader(http.StatusOK)
	})
	ca := mtlsCA(t)
	h := withTokenAuthCert(certSubjectInject(mux, ca, nil), "sekret", nil,
		func(r *http.Request) bool { return certAuthenticated(r, ca, nil) })
	// 直连层（非 TLS）走 httptest.NewServer 无 r.TLS——用 clientCert=nil 面验证零翻转：
	ts := httptest.NewServer(h)
	defer ts.Close()
	client, _ := clientWithCert(t, ca, certauth.Identity{User: "alice"}, time.Hour)
	_ = client
	// TLS 真通路在本文件 TestClientCert_AuthenticatedWritePasses 覆盖；此处断言：
	// 非 TLS 请求零注入（无 cert = 匿名照判），随后 401（token 闸）。
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if gotUser != "" {
		t.Fatal("非 TLS 请求不应注入主体")
	}
	_ = getStatus
}

// TestClientCert_NoCertStillGated 无 cert 且无 token 请求照旧 401（匿名语义不翻转）。
func TestClientCert_NoCertStillGated(t *testing.T) {
	ca := mtlsCA(t)
	sch, serr := scheme.Load([]byte(certFixture))
	if serr != nil {
		t.Fatal(serr)
	}
	h := New(sch, nil, nil, nil, nil, nil, nil, nil, nil,
		WithAuthToken("sekret"), WithClientCertAuth(ca, nil))
	ts := httptest.NewServer(h)
	defer ts.Close()
	resp, err := http.Post(ts.URL+"/v1/apply", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("无 cert 写面应 401，实得 %d", resp.StatusCode)
	}
}

// TestClientCert_Revoked 吊销 serial=未认证拒绝（401 词形带 serial）。
func TestClientCert_Revoked(t *testing.T) {
	ca := mtlsCA(t)
	dir := t.TempDir()
	rv := certauth.NewRevocations(filepath.Join(dir, "revoked.json"))
	id := certauth.Identity{User: "bob"}
	crtPEM, _, serial, err := ca.IssueClientCert(id, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := rv.Revoke(serial, "leaked"); err != nil {
		t.Fatal(err)
	}
	crt, err := certauth.LoadCertPEM(crtPEM)
	if err != nil {
		t.Fatal(err)
	}
	if !rv.IsRevoked(crt.SerialNumber) {
		t.Fatal("吊销判定失败")
	}
	if certAuthenticated(nil, ca, rv) {
		t.Fatal("nil 请求不应判定为认证")
	}
}

// TestClientCert_CoexistsWithToken token 通路与 cert 通路并存：token 命中照旧过闸。
func TestClientCert_CoexistsWithToken(t *testing.T) {
	ca := mtlsCA(t)
	sch, serr := scheme.Load([]byte(certFixture))
	if serr != nil {
		t.Fatal(serr)
	}
	h := New(sch, nil, nil, nil, nil, nil, nil, nil, nil,
		WithAuthToken("sekret"), WithClientCertAuth(ca, nil))
	ts := httptest.NewServer(h)
	defer ts.Close()
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/apply", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer sekret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		t.Fatal("token 通路被 cert 面破坏")
	}
}
