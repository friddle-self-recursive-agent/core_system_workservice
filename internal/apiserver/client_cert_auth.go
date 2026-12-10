// client_cert_auth.go —— #269 类 k8s 客户端证书授权（mTLS）中间件。
//
// 语义：
//   - 仅 TLS 面生效：r.TLS 携带 CA 验过的 client cert（cored 装配 ClientAuth=
//     RequireAndVerifyClientCert + ClientCAs）时，证书映射为主体（certauth.MapCertToSubject：
//     CN→user、O→groups、OU→roles），注入 X-Core-Subject——认证层结论覆盖客户端显式头与
//     请求体 subject（permission.md 规则 8：注入权归认证层，显式头不得覆盖已认证主体）。
//     来源 cert 随请求上下文下传并落审计列；映射规则每请求留痕（certauth.AuditMap 结构化 stderr 行）。
//   - 证书认证过 = 过 token 写面闸（与 env-token / SSO 会话票并存三选一）。
//   - 吊销：serial 命中吊销账本 = 按未认证拒绝（401），不注入主体。
//   - 非 TLS / 无 client cert 请求零翻转——cookie session、User token、env-token 通路不变。
package apiserver

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/certauth"
)

// timeNow 判定时钟（包级变量——测试可拨快进验过期词形）。
var timeNow = time.Now

// mustSetHeaderJSON 主体 JSON 化落头（marshal 失败=静默跳过——头缺席照走匿名判定拒绝）。
func mustSetHeaderJSON(r *http.Request, name string, v any) {
	if raw, err := json.Marshal(v); err == nil {
		r.Header.Set(name, string(raw))
	}
}

// loadCAPool PEM CA 证书池装配（ca.crt 文件——内置自签或外部指定 CA 同口径）。
func loadCAPool(caFile string) (*x509.CertPool, error) {
	raw, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("client-ca 读失败: %w", err)
	}
	pool := x509.NewCertPool()
	rest := raw
	n := 0
	for len(rest) > 0 {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type == "CERTIFICATE" {
			if crt, err := x509.ParseCertificate(block.Bytes); err == nil {
				pool.AddCert(crt)
				n++
			}
		}
	}
	if n == 0 {
		return nil, fmt.Errorf("client-ca %s 无可解析证书", caFile)
	}
	return pool, nil
}

// WithClientCertAuth 注入客户端证书授权面（ca=验证 CA；rv=吊销账本——nil=不吊销判定，
// 留钩子位）。ca 为 nil=面关闭（零翻转）。
func WithClientCertAuth(ca *certauth.CA, rv *certauth.Revocations) Option {
	return func(o *options) { o.clientCertCA = ca; o.clientCertRevocations = rv }
}

// certSubjectInject 主体注入（innermost——mux 前最后一层）。证书认证成功时在响应头留
// X-Core-Authenticated-By: client-cert（调试可见；不改变业务响应词形）。
func certSubjectInject(next http.Handler, ca *certauth.CA, rv *certauth.Revocations) http.Handler {
	if ca == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if crt := clientCert(r); crt != nil && ca.VerifyChain(crt, timeNow()) == nil {
			if rv != nil && rv.IsRevoked(crt.SerialNumber) {
				writeJSON(w, http.StatusUnauthorized, map[string]any{
					"error": "unauthorized",
					"hint":  "client certificate revoked（serial=" + crt.SerialNumber.Text(16) + "）",
				})
				return
			}
			user, groups, roles := certauth.MapCertToSubject(crt)
			if user != "" {
				// 认证结论无条件注入：客户端自带 X-Core-Subject 不得覆盖证书映射主体
				// （permission.md 规则 8）；来源 cert 落请求上下文，下游忽略请求体 subject。
				subj := subjectRequest{User: user, Groups: groups, Roles: roles}
				mustSetHeaderJSON(r, SubjectHeader, subj)
				r = withSubjectSource(r, SubjectSourceCert)
				w.Header().Set("X-Core-Authenticated-By", "client-cert")
				w.Header().Set("X-Core-Subject-Source", SubjectSourceCert)
				certauth.AuditMap(crt.SerialNumber.Text(16), user, groups, roles)
			}
		}
		next.ServeHTTP(w, r)
	})
}

// clientCert 提取本请求的客户端叶子证书（非 TLS / 未握手 / 无 peer cert = nil）。
func clientCert(r *http.Request) *x509.Certificate {
	if r.TLS == nil || !r.TLS.HandshakeComplete {
		return nil
	}
	if len(r.TLS.PeerCertificates) == 0 {
		return nil
	}
	return r.TLS.PeerCertificates[0]
}

// certAuthenticated token 闸并存判定：有效 client cert（CA 验过 + 未吊销 + CN 可映射）=
// 已认证。用于 withTokenAuth 写面放行——证书请求过闸、无 cert 请求照走 token/session 判定。
func certAuthenticated(r *http.Request, ca *certauth.CA, rv *certauth.Revocations) bool {
	if r == nil || ca == nil {
		return false
	}
	crt := clientCert(r)
	if crt == nil || ca.VerifyChain(crt, timeNow()) != nil {
		return false
	}
	if rv != nil && rv.IsRevoked(crt.SerialNumber) {
		return false
	}
	user, _, _ := certauth.MapCertToSubject(crt)
	return user != ""
}

// TLSConfigClientCert 服务端 TLS 装配（cored run 期，导出供装配层）：server cert+key 必配；
// client-ca 在场 = 开启 client-cert 认证（RequireAndVerifyClientCert——证书缺验=握手即拒，
// 匿名语义 fail-closed 不变）。
func TLSConfigClientCert(certFile, keyFile, caFile string) (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, err
	}
	cfg := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	if caFile != "" {
		pool, err := loadCAPool(caFile)
		if err != nil {
			return nil, err
		}
		cfg.ClientCAs = pool
		cfg.ClientAuth = tls.RequireAndVerifyClientCert
	}
	return cfg, nil
}
