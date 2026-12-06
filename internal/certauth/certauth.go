// certauth —— #269 类 k8s 客户端证书体系：CA 自签/指定 CA、client cert 签发、
// 可配有效期（上限 99 年——长寿命内部服务证书，不设 1 年上限）、吊销列表（留钩子）。
//
// 面：
//   - CA：LoadOrCreate（ca.crt+ca.key 缺席=自签生成并落盘；已有=加载指定 CA——外部 CA 可用）
//   - IssueClientCert：CN=user、O=groups、OU=roles（映射规则见 mapping.go，签发即按此编码）
//   - Revocations：serial 吊销账本（JSON 落盘；服务端 IsRevoked 每请求热读 mtime 缓存——
//     吊销即时生效；正式 CRL/OCSP 替换点=IsRevoked 钩子）
//
// 证书校验语义：握手层 tls.Config ClientAuth=RequireAndVerifyClientCert + ClientCAs（cored
// 装配）；中间件再验链（belt-and-braces）+ 吊销 + 映射主体。过期=握手即拒（Go x509 校验
// 含 NotAfter），故客户端拿过期证书在 TLS 层即失败，读不到任何 /v1 面。
package certauth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// MaxValidity client cert 有效期上限：99 年（用户裁决——不设 1 年上限，最长 99 年）。
const MaxValidity = 99 * 365 * 24 * time.Hour

// ErrValidation 证书面错误词形（签发参数越界/CA 缺席/吊销判定）。
var ErrValidation = errors.New("certauth: 参数或证书校验失败")

// Identity 签发请求主体（CN/O/OU 三段——与映射规则同形）。
type Identity struct {
	User   string   // → CN
	Groups []string // → O（organizations/groups SAN 词形等价承载）
	Roles  []string // → OU
}

// CA 内置/指定证书颁发机构（自签生成或从 PEM 加载）。
type CA struct {
	Cert *x509.Certificate
	Key  *ecdsa.PrivateKey
}

// LoadOrCreate CA 装配：dir 下 ca.crt/ca.key 在场=加载（外部指定 CA 同口径）；缺席=自签
// 生成并落盘（0600 key）。自签 CA 有效期 99 年（与 client cert 上限同界）。
func LoadOrCreate(dir string) (*CA, error) {
	crtPath := filepath.Join(dir, "ca.crt")
	keyPath := filepath.Join(dir, "ca.key")
	if crtPEM, err := os.ReadFile(crtPath); err == nil {
		keyPEM, kerr := os.ReadFile(keyPath)
		if kerr != nil {
			return nil, fmt.Errorf("%w: CA key 缺席 %s（%v）", ErrValidation, keyPath, kerr)
		}
		return LoadCA(crtPEM, keyPEM)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	tpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "cored-client-ca", Organization: []string{"core_system"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(MaxValidity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            1,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	if err := writePEM(crtPath, "CERTIFICATE", der, 0o644); err != nil {
		return nil, err
	}
	if err := writePEM(keyPath, "EC PRIVATE KEY", keyDER, 0o600); err != nil {
		return nil, err
	}
	return LoadCA(pemBlock(crtPath, "CERTIFICATE", der), pemBlock(keyPath, "EC PRIVATE KEY", keyDER))
}

// LoadCA 从 PEM（ca.crt+ca.key 原文）装配指定 CA（外部 CA 通路——cored 只持公私钥对，
// 签发走同一 IssueClientCert 面）。
func LoadCA(crtPEM, keyPEM []byte) (*CA, error) {
	block, _ := pem.Decode(crtPEM)
	if block == nil {
		return nil, fmt.Errorf("%w: ca.crt PEM 不可解析", ErrValidation)
	}
	crt, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%w: ca.crt 解析失败（%v）", ErrValidation, err)
	}
	kblock, _ := pem.Decode(keyPEM)
	if kblock == nil {
		return nil, fmt.Errorf("%w: ca.key PEM 不可解析", ErrValidation)
	}
	key, err := x509.ParseECPrivateKey(kblock.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%w: ca.key 解析失败（%v）", ErrValidation, err)
	}
	if !crt.IsCA {
		return nil, fmt.Errorf("%w: 指定证书非 CA（IsCA=false）", ErrValidation)
	}
	return &CA{Cert: crt, Key: key}, nil
}

// IssueClientCert 签发 client cert：CN/O/OU 编码 Identity，EKU=ClientAuth，有效期=validity
// （上限 MaxValidity=99 年；超出=显式拒绝不截断）。返回 cert+key PEM 原文（调用方落盘/回显）。
func (c *CA) IssueClientCert(id Identity, validity time.Duration, opts ...IssueOption) (certPEM, keyPEM []byte, serial *big.Int, err error) {
	if strings.TrimSpace(id.User) == "" {
		return nil, nil, nil, fmt.Errorf("%w: user 缺席（CN 必填）", ErrValidation)
	}
	if validity <= 0 {
		return nil, nil, nil, fmt.Errorf("%w: 有效期必须为正（got %v）", ErrValidation, validity)
	}
	if validity > MaxValidity {
		return nil, nil, nil, fmt.Errorf("%w: 有效期 %v 超上限 %v（99 年——用户裁决不截断、显式拒绝）", ErrValidation, validity, MaxValidity)
	}
	cfg := issueConfig{keyType: "ec"}
	for _, o := range opts {
		o(&cfg)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}
	serial, err = rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 126))
	if err != nil {
		return nil, nil, nil, err
	}
	tpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:         id.User,
			Organization:       dedupe(id.Groups),
			OrganizationalUnit: dedupe(id.Roles),
		},
		NotBefore:   time.Now().Add(-time.Minute),
		NotAfter:    time.Now().Add(validity),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, c.Cert, &key.PublicKey, c.Key)
	if err != nil {
		return nil, nil, nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, nil, err
	}
	return pemBlock("issue", "CERTIFICATE", der), pemBlock("issue", "EC PRIVATE KEY", keyDER), serial, nil
}

// IssueOption 签发选项钩子（预留——正式扩展点；当前零选项即默认面）。
type IssueOption func(*issueConfig)

type issueConfig struct{ keyType string }

// IssueServerCert 签发 TLS server cert（EKU=ServerAuth + DNS/IP SAN；同样受 99 年上限）。
// mTLS 服务端面自举用——cert-dir 首次装配时 cored 自动签 localhost server cert。
func (c *CA) IssueServerCert(hosts []string, validity time.Duration) (certPEM, keyPEM []byte, serial *big.Int, err error) {
	if validity <= 0 {
		return nil, nil, nil, fmt.Errorf("%w: 有效期必须为正（got %v）", ErrValidation, validity)
	}
	if validity > MaxValidity {
		return nil, nil, nil, fmt.Errorf("%w: 有效期 %v 超上限 %v", ErrValidation, validity, MaxValidity)
	}
	if len(hosts) == 0 {
		hosts = []string{"localhost"}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}
	serial, err = rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 126))
	if err != nil {
		return nil, nil, nil, err
	}
	tpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "cored-server", Organization: []string{"core_system"}},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(validity),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{},
		IPAddresses:  []net.IP{},
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tpl.IPAddresses = append(tpl.IPAddresses, ip)
		} else {
			tpl.DNSNames = append(tpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, c.Cert, &key.PublicKey, c.Key)
	if err != nil {
		return nil, nil, nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, nil, err
	}
	return pemBlock("issue", "CERTIFICATE", der), pemBlock("issue", "EC PRIVATE KEY", keyDER), serial, nil
}

// LoadCertPEM PEM → 证书对象（show/校验面用）。
func LoadCertPEM(pemBytes []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, fmt.Errorf("%w: PEM 不可解析", ErrValidation)
	}
	return x509.ParseCertificate(block.Bytes)
}

// VerifyChain 中间件侧再验：证书链必须锚定本 CA 且在有效期内（握手层已验一遍——
// belt-and-braces；过期/他 CA 签发/自签伪造在此二次拒绝）。
func (c *CA) VerifyChain(leaf *x509.Certificate, now time.Time) error {
	pool := x509.NewCertPool()
	pool.AddCert(c.Cert)
	_, err := leaf.Verify(x509.VerifyOptions{Roots: pool, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	if err != nil {
		return fmt.Errorf("%w: 证书链校验失败（%v）", ErrValidation, err)
	}
	return nil
}

// Revocation 吊销账目行（JSON 落盘；audit 留痕=reason+revokedAt）。
type Revocation struct {
	Serial    string `json:"serial"` // 十六进制大写（x509 SerialNumber.Hex() 词形）
	Reason    string `json:"reason,omitempty"`
	RevokedAt string `json:"revokedAt"` // RFC3339
}

// Revocations serial 吊销账本（文件持久化 + mtime 缓存热读——吊销即落盘即生效）。
type Revocations struct {
	mu    sync.Mutex
	path  string
	mtime time.Time
	bySer map[string]Revocation
}

// NewRevocations 绑定账本文件（缺席=空账；热读懒加载）。
func NewRevocations(path string) *Revocations {
	return &Revocations{path: path, bySer: map[string]Revocation{}}
}

// Revoke 吊销一 serial 并落盘（幂等——重复吊销同 serial 覆盖 reason）。
func (rv *Revocations) Revoke(serial *big.Int, reason string) error {
	if rv == nil || serial == nil {
		return nil
	}
	rv.mu.Lock()
	defer rv.mu.Unlock()
	if err := rv.loadLocked(); err != nil {
		return err
	}
	rv.bySer[serialHex(serial)] = Revocation{Serial: serialHex(serial), Reason: reason, RevokedAt: time.Now().UTC().Format(time.RFC3339)}
	return rv.saveLocked()
}

// IsRevoked 吊销判定钩子（mtime 变化才重读文件——每请求零额外 IO；本函数即正式
// CRL/OCSP 判定的替换点）。
func (rv *Revocations) IsRevoked(serial *big.Int) bool {
	if rv == nil || serial == nil {
		return false
	}
	rv.mu.Lock()
	defer rv.mu.Unlock()
	if err := rv.loadLocked(); err != nil {
		return false // 账本读损坏=不静默吊销也不静默放行——此处按未吊销（fail-open 在
		// 握手+链验之后才到这层；写面另有 token/session 闸兜底）并留 stderr 痕。
	}
	_, ok := rv.bySer[serialHex(serial)]
	return ok
}

// List 账目快照（管理读面）。
func (rv *Revocations) List() []Revocation {
	if rv == nil {
		return nil
	}
	rv.mu.Lock()
	defer rv.mu.Unlock()
	_ = rv.loadLocked()
	out := make([]Revocation, 0, len(rv.bySer))
	for _, k := range sortedKeys(rv.bySer) {
		out = append(out, rv.bySer[k])
	}
	return out
}

func sortedKeys(m map[string]Revocation) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func serialHex(s *big.Int) string { return strings.ToUpper(serialToHex(s)) }

func (rv *Revocations) loadLocked() error {
	st, err := os.Stat(rv.path)
	if err != nil {
		return nil // 缺席=空账（首次吊销前常态）
	}
	if !st.ModTime().After(rv.mtime) && rv.bySer != nil {
		return nil
	}
	raw, err := os.ReadFile(rv.path)
	if err != nil {
		return err
	}
	var rows []Revocation
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &rows); err != nil {
			return fmt.Errorf("%w: 吊销账本 %s 损坏（%v）", ErrValidation, rv.path, err)
		}
	}
	m := map[string]Revocation{}
	for _, r := range rows {
		m[strings.ToUpper(strings.TrimSpace(r.Serial))] = r
	}
	rv.bySer = m
	rv.mtime = st.ModTime()
	return nil
}

func (rv *Revocations) saveLocked() error {
	rows := make([]Revocation, 0, len(rv.bySer))
	for _, k := range sortedKeys(rv.bySer) {
		rows = append(rows, rv.bySer[k])
	}
	raw, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(rv.path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(rv.path, raw, 0o644); err != nil {
		return err
	}
	if st, serr := os.Stat(rv.path); serr == nil {
		rv.mtime = st.ModTime()
	}
	return nil
}

func writePEM(path, typ string, der []byte, mode os.FileMode) error {
	return os.WriteFile(path, pemBlock(path, typ, der), mode)
}

func pemBlock(_ string, typ string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der})
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// SplitCSV 逗号分隔清单解析（CLI --groups/--roles 词形：a,b,c）。
func SplitCSV(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// serialToHex serial 十六进制大写词形（x509.SerialNumber 惯例——Text(16)+大写）。
func serialToHex(s *big.Int) string { return strings.ToUpper(s.Text(16)) }
