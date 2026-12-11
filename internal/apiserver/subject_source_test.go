// subject_source_test.go —— #453 规则 8 回归：主体注入权归认证层，客户端显式头/请求体
// subject 不得覆盖 cert/session 认证结论；本地信任模式保留既有声明通路。
package apiserver

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/certauth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usersys"
)

// Test453_CertSubjectOverridesExplicitHeaderAndBody mTLS 证书映射主体无条件覆盖客户端
// 自带的 X-Core-Subject 与请求体 subject——封堵「自带 global/admin 头零成本提权」洞。
func Test453_CertSubjectOverridesExplicitHeaderAndBody(t *testing.T) {
	ca := mtlsCA(t)
	_, crt := clientWithCert(t, ca, certauth.Identity{
		User: "alice", Groups: []string{"ops"}, Roles: []string{"role/viewer"},
	}, time.Hour)

	req := httptest.NewRequest(http.MethodPost, "/v1/apply", nil)
	req.TLS = &tls.ConnectionState{HandshakeComplete: true, PeerCertificates: []*x509.Certificate{crt}}
	req.Header.Set(SubjectHeader, `{"user":"attacker","roles":["global/admin"]}`)

	bodySub := &subjectRequest{User: "body-attacker", Roles: []string{"global/admin"}}
	var gotAuthBy string
	h := certSubjectInject(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuthBy = w.Header().Get("X-Core-Authenticated-By")
		sub := subjectFrom(r, bodySub)
		if sub.User != "alice" {
			t.Errorf("证书主体应覆盖显式头/请求体: user=%q", sub.User)
		}
		if sub.Source != SubjectSourceCert {
			t.Errorf("来源应标注 cert: %q", sub.Source)
		}
		if !strings.HasSuffix(sub.SourceID(), "@cert") {
			t.Errorf("审计列应带主体来源: %q", sub.SourceID())
		}
		for _, role := range sub.Roles {
			if role == "global/admin" {
				t.Errorf("攻击者角色不得穿透证书主体: %v", sub.Roles)
			}
		}
	}), ca, nil)
	h.ServeHTTP(httptest.NewRecorder(), req)
	if gotAuthBy != "client-cert" {
		t.Fatalf("认证标注缺失: %q", gotAuthBy)
	}
}

// Test453_SessionSubjectOverridesExplicitHeaderAndBody 登录会话主体覆盖客户端显式头与
// 请求体 subject；证书已在场时证书优先、会话不改写（cert > session）。
func Test453_SessionSubjectOverridesExplicitHeaderAndBody(t *testing.T) {
	ledger := usersys.New()
	sess, err := ledger.LoginExternal(nil, usersys.ExternalIdentity{
		Subject: "s1", Username: "friddle", Groups: []string{"fio-admin"},
		Roles: []string{"role/global/admin"},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	bodySub := &subjectRequest{User: "body-attacker", Roles: []string{"global/admin"}}
	var sessionSeen string
	hSession := withSessionSubject(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sub := subjectFrom(r, bodySub)
		raw, _ := json.Marshal(sub)
		sessionSeen = string(raw)
		if sub.User != "user/global/friddle" {
			t.Errorf("会话主体应覆盖显式头/请求体: %q", sessionSeen)
		}
		if sub.Source != SubjectSourceSession || !strings.HasSuffix(sub.SourceID(), "@session") {
			t.Errorf("来源应标注 session: %q", sub.SourceID())
		}
	}), ledger, nil, "")

	req := httptest.NewRequest(http.MethodPost, "/v1/apply", nil)
	req.AddCookie(&http.Cookie{Name: usersSessionCookie, Value: sess.Token})
	req.Header.Set(SubjectHeader, `{"user":"host-injected","roles":["global/admin"]}`)
	hSession.ServeHTTP(httptest.NewRecorder(), req)

	// 证书已在场（source=cert）时会话不改写证书主体。
	var certSeen string
	hCert := withSessionSubject(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sub := subjectFrom(r, nil)
		raw, _ := json.Marshal(sub)
		certSeen = string(raw)
	}), ledger, nil, "")
	req2 := httptest.NewRequest(http.MethodPost, "/v1/apply", nil)
	req2.AddCookie(&http.Cookie{Name: usersSessionCookie, Value: sess.Token})
	req2 = withSubjectSource(req2, SubjectSourceCert)
	req2.Header.Set(SubjectHeader, `{"user":"cert-owner"}`)
	hCert.ServeHTTP(httptest.NewRecorder(), req2)
	if !strings.Contains(certSeen, `"User":"cert-owner"`) || !strings.Contains(certSeen, `"Source":"cert"`) {
		t.Fatalf("证书在场时会话不得改写主体: %q", certSeen)
	}
}

// Test453_LocalTrustKeepsExplicitDeclarations 无认证装配（本地信任）时请求体 subject
// 优先、缺席回退显式头，来源标 local-trust——单机调试通路零翻转。
func Test453_LocalTrustKeepsExplicitDeclarations(t *testing.T) {
	bodySub := &subjectRequest{User: "local-agent", Roles: []string{"global/admin"}}
	req := httptest.NewRequest(http.MethodPost, "/v1/apply", nil)
	req.Header.Set(SubjectHeader, `{"user":"header-agent"}`)
	sub := subjectFrom(req, bodySub)
	if sub.User != "local-agent" || sub.Source != SubjectSourceLocalTrust {
		t.Fatalf("本地信任请求体应优先: %+v", sub)
	}
	if authenticatedSubject(req) {
		t.Fatal("无认证装配不应标为已认证主体")
	}
	sub2 := subjectFrom(req, nil)
	if sub2.User != "header-agent" || sub2.Source != SubjectSourceLocalTrust {
		t.Fatalf("本地信任显式头应回退生效: %+v", sub2)
	}
	if strings.Contains(sub.SourceID(), "@") {
		t.Fatalf("本地信任审计词形维持既有主体: %q", sub.SourceID())
	}
}
