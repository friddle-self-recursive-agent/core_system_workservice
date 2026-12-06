// certauth_test.go —— #269：CA 装配/自签、client cert 签发/校验、99 年上限、过期拒绝、
// CN/O/OU→user/groups/roles 映射、吊销账本热读。
package certauth

import (
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestCA(t *testing.T) (*CA, string) {
	t.Helper()
	dir := t.TempDir()
	ca, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatalf("LoadOrCreate: %v", err)
	}
	return ca, dir
}

// TestCALoadOrCreate 自签生成 + 二次加载幂等（同 serial=1 CA 证书——不重复生成）。
func TestCALoadOrCreate(t *testing.T) {
	ca, dir := newTestCA(t)
	if !ca.Cert.IsCA {
		t.Fatal("自签 CA IsCA=false")
	}
	again, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatalf("二次加载: %v", err)
	}
	if !again.Cert.Equal(ca.Cert) {
		t.Fatal("二次装配生成新 CA（应复用已落盘 CA）")
	}
	if _, err := os.Stat(filepath.Join(dir, "ca.key")); err != nil {
		t.Fatal("ca.key 未落盘")
	}
}

// TestLoadCAExternal 指定外部 CA（PEM 原文加载——不要求在磁盘特定路径）。
func TestLoadCAExternal(t *testing.T) {
	ca, _ := newTestCA(t)
	crtPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Cert.Raw})
	keyDER, err := x509.MarshalECPrivateKey(ca.Key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	fromPEM, err := LoadCA(crtPEM, keyPEM)
	if err != nil {
		t.Fatalf("LoadCA: %v", err)
	}
	if !fromPEM.Cert.Equal(ca.Cert) {
		t.Fatal("PEM 加载后证书不一致")
	}
}

// TestIssueClientCert_99Years 99 年有效期可签发（不设 1 年上限）。
func TestIssueClientCert_99Years(t *testing.T) {
	ca, _ := newTestCA(t)
	crtPEM, _, serial, err := ca.IssueClientCert(Identity{User: "alice", Groups: []string{"ops"}, Roles: []string{"admin"}}, MaxValidity)
	if err != nil {
		t.Fatalf("签发 99 年: %v", err)
	}
	crt, err := LoadCertPEM(crtPEM)
	if err != nil {
		t.Fatal(err)
	}
	if got := crt.NotAfter.Sub(crt.NotBefore); got < 99*364*24*time.Hour {
		t.Fatalf("有效期不足 99 年: %v", got)
	}
	if serial == nil || serial.Sign() <= 0 {
		t.Fatal("serial 缺席")
	}
	_ = crtPEM
}

// TestIssueClientCert_Over99Rejected 超 99 年=显式拒绝（不截断）。
func TestIssueClientCert_Over99Rejected(t *testing.T) {
	ca, _ := newTestCA(t)
	if _, _, _, err := ca.IssueClientCert(Identity{User: "a"}, MaxValidity+24*time.Hour); err == nil {
		t.Fatal("超上限应拒绝")
	}
	if _, _, _, err := ca.IssueClientCert(Identity{User: "a"}, -time.Hour); err == nil {
		t.Fatal("负有效期应拒绝")
	}
	if _, _, _, err := ca.IssueClientCert(Identity{User: " "}, time.Hour); err == nil {
		t.Fatal("user 缺席应拒绝")
	}
}

// TestVerifyChain_Expired 过期证书链校验拒绝（mTLS 握手层同判据——Go x509 校验含 NotAfter）。
func TestVerifyChain_Expired(t *testing.T) {
	ca, _ := newTestCA(t)
	crtPEM, _, _, err := ca.IssueClientCert(Identity{User: "shortlived"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	crt, err := LoadCertPEM(crtPEM)
	if err != nil {
		t.Fatal(err)
	}
	if err := ca.VerifyChain(crt, time.Now()); err != nil {
		t.Fatalf("有效期内应通过: %v", err)
	}
	if err := ca.VerifyChain(crt, crt.NotAfter.Add(time.Minute)); err == nil {
		t.Fatal("过期后应拒绝")
	}
}

// TestVerifyChain_ForeignCA 他 CA 签发的证书拒绝（伪造/换 CA 防线）。
func TestVerifyChain_ForeignCA(t *testing.T) {
	ca, _ := newTestCA(t)
	other, _ := newTestCA(t)
	pemCrt, _, _, _ := other.IssueClientCert(Identity{User: "mallory"}, time.Hour)
	crt, err := LoadCertPEM(pemCrt)
	if err != nil {
		t.Fatal(err)
	}
	if err := ca.VerifyChain(crt, time.Now()); err == nil {
		t.Fatal("他 CA 证书应拒绝")
	}
}

// TestMapCertToSubject CN→user、O→groups、OU→roles 映射规则（k8s 词形）。
func TestMapCertToSubject(t *testing.T) {
	ca, _ := newTestCA(t)
	pemCrt, _, _, _ := ca.IssueClientCert(Identity{
		User:   "alice",
		Groups: []string{"ops", "platform"},
		Roles:  []string{"admin", "approver"},
	}, time.Hour)
	crt, _ := LoadCertPEM(pemCrt)
	user, groups, roles := MapCertToSubject(crt)
	if user != "alice" {
		t.Fatalf("CN→user: got %q", user)
	}
	if strings.Join(groups, ",") != "ops,platform" {
		t.Fatalf("O→groups: %v", groups)
	}
	if strings.Join(roles, ",") != "admin,approver" {
		t.Fatalf("OU→roles: %v", roles)
	}
	if crt.KeyUsage&x509.KeyUsageDigitalSignature == 0 {
		t.Fatal("client cert 缺 DigitalSignature KeyUsage")
	}
	hasClientAuth := false
	for _, e := range crt.ExtKeyUsage {
		if e == x509.ExtKeyUsageClientAuth {
			hasClientAuth = true
		}
	}
	if !hasClientAuth {
		t.Fatal("缺 ClientAuth EKU")
	}
}

// TestIssueServerCert server cert SAN 编排（DNS/IP 分流）+ 99 年上限同样生效。
func TestIssueServerCert(t *testing.T) {
	ca, _ := newTestCA(t)
	pemCrt, _, _, err := ca.IssueServerCert([]string{"localhost", "203.0.113.115"}, MaxValidity)
	if err != nil {
		t.Fatalf("server cert: %v", err)
	}
	crt, _ := LoadCertPEM(pemCrt)
	if len(crt.DNSNames) != 1 || crt.DNSNames[0] != "localhost" {
		t.Fatalf("DNS SAN: %v", crt.DNSNames)
	}
	if len(crt.IPAddresses) != 1 || crt.IPAddresses[0].String() != "203.0.113.115" {
		t.Fatalf("IP SAN: %v", crt.IPAddresses)
	}
	if _, _, _, err := ca.IssueServerCert(nil, MaxValidity+time.Hour); err == nil {
		t.Fatal("server cert 超 99 年应拒绝")
	}
}

// TestRevocations_RevokeAndHotReload 吊销落盘 + 新账本实例热读到同一份（跨进程生效语义）。
func TestRevocations_RevokeAndHotReload(t *testing.T) {
	ca, dir := newTestCA(t)
	rv := NewRevocations(filepath.Join(dir, "revoked.json"))
	_, _, serial, err := ca.IssueClientCert(Identity{User: "bob"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if rv.IsRevoked(serial) {
		t.Fatal("未吊销不应命中")
	}
	if err := rv.Revoke(serial, "leaked"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if !rv.IsRevoked(serial) {
		t.Fatal("吊销后应命中")
	}
	// 新实例（模拟服务端重启/另一进程）热读同一账本文件。
	rv2 := NewRevocations(filepath.Join(dir, "revoked.json"))
	if !rv2.IsRevoked(serial) {
		t.Fatal("跨实例热读失败")
	}
	rows := rv2.List()
	if len(rows) != 1 || rows[0].Reason != "leaked" {
		t.Fatalf("账目行: %+v", rows)
	}
	// 未吊销 serial 不误伤。
	if rv2.IsRevoked(big.NewInt(999999)) {
		t.Fatal("无关 serial 误伤")
	}
}
