// dualface_test.go —— issue #297 HTTP 与 HTTPS(mTLS) 双监听并存装配面：真实回环
// （HTTP 明文 listener + TLS mTLS listener 同 handler）——HTTP 面 token/SSO 词形不变、
// HTTPS 面 cert 通行/无 cert 握手即拒（fail-closed）、healthz faces 双面都报、
// --cert-dir 关闭=单 HTTP 面零翻转。
package main

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	apiserver "github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/certauth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// dualFixture minimal scheme（apiserver/client_cert_auth_test.go certFixture 同款最小面）。
const dualFixture = `apiVersion: core/v1
kind: Scheme
metadata: {name: default, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
    - {kind: Agent, builtin: true, storage: global/agents/<name>/agent.yaml}
  eventTypes: []
`

// certClient 装配带 client cert 的 HTTPS client（CA 根入 RootCAs）。
func certClient(t *testing.T, ca *certauth.CA, id certauth.Identity, validity time.Duration) *http.Client {
	t.Helper()
	crtPEM, keyPEM, _, err := ca.IssueClientCert(id, validity)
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
	pool := x509.NewCertPool()
	pool.AddCert(ca.Cert)
	return &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{
		Certificates: []tls.Certificate{cert}, RootCAs: pool, MinVersion: tls.VersionTLS12,
	}}}
}

// startDualFace 真实双监听（main.go run() 装配词形同构）：HTTP 明文面 + HTTPS mTLS 面
// 挂同一 apiserver handler（cert 通路按 r.TLS 判定面；certDir="" = 单 HTTP 面零翻转）。
func startDualFace(t *testing.T, certDir string) (httpURL, httpsURL string, ca *certauth.CA, closeFn func()) {
	t.Helper()
	sch, err := scheme.Load([]byte(dualFixture))
	if err != nil {
		t.Fatalf("载入 fixture 失败: %v", err)
	}
	var opts []apiserver.Option
	opts = append(opts, apiserver.WithAuthToken("sekret"))
	if certDir != "" {
		ca, err = certauth.LoadOrCreate(certDir)
		if err != nil {
			t.Fatalf("CA 装配失败: %v", err)
		}
		opts = append(opts, apiserver.WithClientCertAuth(ca, certauth.NewRevocations(filepath.Join(certDir, "revoked.json"))))
		opts = append(opts, apiserver.WithFaceInfo("127.0.0.1:0", "127.0.0.1:0"))
	}
	handler := apiserver.New(sch, nil, nil, nil, nil, nil, nil, nil, nil, opts...)

	httpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	httpURL = "http://" + httpLn.Addr().String()
	var tlsSrv *httptest.Server
	if ca != nil {
		// server cert 自举 + TLSConfigClientCert——main.go 双面装配同词形。
		crtPEM, keyPEM, _, err := ca.IssueServerCert([]string{"127.0.0.1", "localhost"}, certauth.MaxValidity)
		if err != nil {
			t.Fatal(err)
		}
		crtPath, keyPath := filepath.Join(certDir, "server.crt"), filepath.Join(certDir, "server.key")
		if err := os.WriteFile(crtPath, crtPEM, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
			t.Fatal(err)
		}
		tlsCfg, err := apiserver.TLSConfigClientCert(crtPath, keyPath, filepath.Join(certDir, "ca.crt"))
		if err != nil {
			t.Fatal(err)
		}
		tcpLn, err := net.Listen("tcp", deriveTLSAddr("", httpLn.Addr().String()))
		if err != nil {
			t.Fatal(err)
		}
		httpsURL = "https://" + tcpLn.Addr().String()
		tlsSrv = httptest.NewUnstartedServer(handler)
		tlsSrv.Listener = tls.NewListener(tcpLn, tlsCfg)
		tlsSrv.Start()
	}
	srv := httptest.NewUnstartedServer(handler)
	srv.Listener = httpLn
	srv.Start()
	return httpURL, httpsURL, ca, func() {
		srv.Close()
		if tlsSrv != nil {
			tlsSrv.Close()
		}
	}
}

// getStatus 状态码 + 正文（请求失败（如 mTLS 握手拒）返回 -1——调用方自行断言）。
func dualGet(t *testing.T, c *http.Client, url string) (int, string) {
	t.Helper()
	resp, err := c.Get(url)
	if err != nil {
		return -1, err.Error()
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// TestDeriveTLSAddr --tls-addr 派生词形：显式照用 / 端口+1 / 随机端口(:0)保留随机。
func TestDeriveTLSAddr(t *testing.T) {
	cases := []struct {
		explicit, httpAddr, want string
	}{
		{"127.0.0.1:9443", "127.0.0.1:8080", "127.0.0.1:9443"}, // 显式优先
		{"", "127.0.0.1:8080", "127.0.0.1:8081"},               // 缺省=端口+1
		{"", "127.0.0.1:0", "127.0.0.1:0"},                     // HTTP 面随机=HTTPS 面随机
		{"", "garbage", "127.0.0.1:0"},                         // 派生无据=兜底随机
	}
	for _, c := range cases {
		if got := deriveTLSAddr(c.explicit, c.httpAddr); got != c.want {
			t.Fatalf("deriveTLSAddr(%q,%q)=%q 期望 %q", c.explicit, c.httpAddr, got, c.want)
		}
	}
}

// TestDualFace_HTTPTokenHTTPSmtls 双面并存主通路：HTTP 面 token 通行/匿名 401（词形零
// 翻转）；HTTPS 面 cert 通行、无 cert 握手即拒（fail-closed 不回退）；healthz faces 双面报。
func TestDualFace_HTTPTokenHTTPSmtls(t *testing.T) {
	certDir := t.TempDir()
	httpURL, httpsURL, ca, closeFn := startDualFace(t, certDir)
	defer closeFn()
	plain := &http.Client{Timeout: 5 * time.Second}

	// healthz 双面：faces=http+https 实际监听地址（探针可读）。
	code, body := dualGet(t, plain, httpURL+"/healthz")
	if code != 200 || !strings.Contains(body, `"https"`) || !strings.Contains(body, `"http"`) {
		t.Fatalf("HTTP 面 healthz 未报双面 faces: %d %s", code, body)
	}
	code, body = dualGet(t, plain, httpURL+"/v1/secrets")
	if code != 401 {
		t.Fatalf("HTTP 面匿名秘密读面应 401，实得 %d %s", code, body)
	}
	// HTTP 面 token 通行（既有 token 词形保留——issue 主诉「HTTP 面消失」的回归断言）。
	// token 通行探针：POST /v1/token-probe 过闸后落 mux 405（未过闸=401）。
	req, _ := http.NewRequest("POST", httpURL+"/v1/token-probe?token=sekret", nil)
	resp, err := plain.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == 401 {
		t.Fatalf("HTTP 面 token 通行被拒: %d", resp.StatusCode)
	}

	// HTTPS 面：带 cert 通行（cert 通路），带 token 也通行（三通路并存）。
	cc := certClient(t, ca, certauth.Identity{User: "probe"}, time.Hour)
	// tlsOnly：信 CA 但无 client cert（token 通路/无 cert fail-closed 探针用）。
	caPool := x509.NewCertPool()
	caPool.AddCert(ca.Cert)
	tlsOnly := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: caPool, MinVersion: tls.VersionTLS12}}}
	code, _ = dualGet(t, cc, httpsURL+"/v1/secrets")
	if code == 401 || code == -1 {
		t.Fatalf("HTTPS 面 cert 通行失败: %d", code)
	}
	// HTTPS 面三通路词形：RequireAndVerifyClientCert 下握手前置门要求 cert 必呈——
	// 无 cert 的纯 token 请求在握手层即拒（fail-closed 不回退；带 cert 请求内 token/
	// session 判定由 withTokenAuthCert 同链并存）。此处断言「无 cert 纯 token」同样握手即拒。
	code, _ = dualGet(t, tlsOnly, httpsURL+"/v1/secrets?token=sekret")
	if code != -1 {
		t.Fatalf("HTTPS 面无 cert 纯 token 应握手即拒（fail-closed），实得 %d", code)
	}

	// HTTPS 面 fail-closed：无 client cert 请求=握手即拒（RequireAndVerifyClientCert——
	// 不得回退为明文放行或 401 词形；连接层直接断）。
	if code, _ := dualGet(t, tlsOnly, httpsURL+"/v1/secrets"); code != -1 {
		t.Fatalf("HTTPS 面无 cert 应握手即拒，实得 %d（fail-closed 回退？）", code)
	}
}

// TestDualFace_HTTPFaceNoCertPath HTTP 面零 cert 词形：cert-dir 开着，HTTP 明文面上
// token 仍是唯一机器通路（cert 通路依赖 r.TLS——明文面零命中，语义不串面）。
func TestDualFace_HTTPFaceNoCertPath(t *testing.T) {
	certDir := t.TempDir()
	httpURL, _, ca, closeFn := startDualFace(t, certDir)
	defer closeFn()
	// 带 cert 的 client 打 HTTP 面：cert 无从呈递（无 TLS 握手）——只能靠 token 判定。
	cc := certClient(t, ca, certauth.Identity{User: "probe"}, time.Hour)
	code, _ := dualGet(t, cc, httpURL+"/v1/secrets")
	if code != 401 {
		t.Fatalf("HTTP 面无 token 应 401（cert 不串明文面）: %d", code)
	}
	reqP, _ := http.NewRequest("POST", httpURL+"/v1/token-probe?token=sekret", nil)
	respP, err := cc.Do(reqP)
	if err != nil {
		t.Fatal(err)
	}
	respP.Body.Close()
	if respP.StatusCode == 401 {
		t.Fatalf("HTTP 面 token 词形应不变: %d", respP.StatusCode)
	}
}

// TestDualFace_CertDirClosedSingleHTTP 关闭 --cert-dir：单 HTTP 面，healthz 无 faces、
// token 词形照旧——旧部署零翻转。
func TestDualFace_CertDirClosedSingleHTTP(t *testing.T) {
	httpURL, _, _, closeFn := startDualFace(t, "")
	defer closeFn()
	plain := &http.Client{Timeout: 5 * time.Second}
	code, body := dualGet(t, plain, httpURL+"/healthz")
	if code != 200 || strings.Contains(body, "faces") {
		t.Fatalf("单面 healthz 应零翻转（无 faces 词形）: %d %s", code, body)
	}
	reqS, _ := http.NewRequest("POST", httpURL+"/v1/token-probe?token=sekret", nil)
	respS, err := plain.Do(reqS)
	if err != nil {
		t.Fatal(err)
	}
	respS.Body.Close()
	if respS.StatusCode == 401 {
		t.Fatalf("单面 token 词形应照旧: %d", respS.StatusCode)
	}
	code, _ = dualGet(t, plain, httpURL+"/v1/secrets")
	if code != 401 {
		t.Fatalf("单面匿名应照旧 401: %d", code)
	}
}
