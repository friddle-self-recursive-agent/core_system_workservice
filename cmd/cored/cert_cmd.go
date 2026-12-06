// cert_cmd.go —— #269 `cored cert` 子命令族：CA 装配/自签、client cert 签发（有效期可配
// 上限 99 年）、TLS server cert 自举签发、吊销、吊销清单。不装配常驻服务（`cored version`
// 同款一次性命令）。
//
// 用法（旗标与动作词任意穿插）：
//
//	core cert -dir /data/certs ca                            # 装配/自签 CA（幂等）
//	core cert -dir /data/certs issue -user alice \
//	    -groups ops,platform -roles admin -years 99 \
//	    -out-crt alice.crt -out-key alice.key                # 签发 client cert
//	core cert -dir /data/certs issue -server -hosts localhost,203.0.113.115 \
//	    -out-crt server.crt -out-key server.key              # 签发 TLS server cert
//	core cert -dir /data/certs revoke -serial 1A2B... -reason leaked
//	core cert -dir /data/certs list-revoked
//
// CA 词形：-dir 下 ca.crt/ca.key 在场=加载（外部指定 CA：把现成 PEM 放进该目录即可）；
// 缺席=自签生成（ECDSA P-256，CA 有效期 99 年）。
package main

import (
	"errors"
	"flag"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/certauth"
)

// maybeCertCommand `cored cert` 子命令识别（main 装配前分流——不进 run()）。
func maybeCertCommand(args []string) bool {
	return len(args) > 0 && args[0] == "cert"
}

// certArgs 旗标桶（全动作共享集——旗标与动作词任意穿插统一解析）。
type certArgs struct {
	dir, user, groups, roles, hosts, outCrt, outKey, serial, reason string
	years                                                           float64
	server                                                          bool
}

func parseCertArgs(tokens []string) (*certArgs, error) {
	fs := flag.NewFlagSet("cert", flag.ContinueOnError)
	a := &certArgs{}
	fs.StringVar(&a.dir, "dir", envOr("CORE_SYSTEM_CERT_DIR", ""), "CA 与吊销账本目录（ca.crt/ca.key/revoked.json）")
	fs.StringVar(&a.user, "user", "", "主体 user（→ CN；client cert 必填）")
	fs.StringVar(&a.groups, "groups", "", "逗号分隔 groups（→ O）")
	fs.StringVar(&a.roles, "roles", "", "逗号分隔 roles（→ OU）")
	fs.Float64Var(&a.years, "years", 0, "有效期（年；上限 99——超出显式拒绝）")
	fs.BoolVar(&a.server, "server", false, "签发 TLS server cert（EKU=ServerAuth；-hosts 给 SAN）")
	fs.StringVar(&a.hosts, "hosts", "", "逗号分隔 DNS/IP SAN（server cert 用；缺省 localhost）")
	fs.StringVar(&a.outCrt, "out-crt", "", "证书 PEM 输出路径（缺省 stdout）")
	fs.StringVar(&a.outKey, "out-key", "", "私钥 PEM 输出路径（缺省 stdout）")
	fs.StringVar(&a.serial, "serial", "", "要吊销的 serial（十六进制）")
	fs.StringVar(&a.reason, "reason", "", "吊销原因（审计留痕）")
	if err := fs.Parse(tokens); err != nil {
		return nil, err
	}
	return a, nil
}

func runCertCommand(args []string) error {
	if len(args) < 2 {
		return errors.New("用法: cored cert -dir <目录> <ca|issue|revoke|list-revoked> [flags]")
	}
	action, a, err := splitCertAction(args[1:])
	if err != nil {
		return err
	}
	if action == "" {
		return errors.New("cert: 缺动作词（ca|issue|revoke|list-revoked）")
	}
	if a.dir == "" {
		return errors.New("cert: -dir 必填（或 export CORE_SYSTEM_CERT_DIR=…）")
	}
	rv := certauth.NewRevocations(filepath.Join(a.dir, "revoked.json"))
	switch action {
	case "ca":
		ca, err := certauth.LoadOrCreate(a.dir)
		if err != nil {
			return err
		}
		fmt.Printf("ca ready subject=%q notAfter=%s\n", ca.Cert.Subject.String(), ca.Cert.NotAfter.UTC().Format(time.RFC3339))
	case "issue":
		return certIssue(a)
	case "revoke":
		return certRevoke(rv, a)
	case "list-revoked":
		for _, r := range rv.List() {
			fmt.Printf("serial=%s revokedAt=%s reason=%s\n", r.Serial, r.RevokedAt, r.Reason)
		}
	default:
		return fmt.Errorf("cert: 未知动作 %q（ca|issue|revoke|list-revoked）", action)
	}
	return nil
}

// splitCertAction 动作词=第一个非旗标 token（带值旗标跳过其值）；剩余 token 进旗标解析。
func splitCertAction(tokens []string) (string, *certArgs, error) {
	valueFlags := map[string]bool{"-dir": true, "-user": true, "-groups": true, "-roles": true,
		"-years": true, "-hosts": true, "-out-crt": true, "-out-key": true, "-serial": true, "-reason": true}
	skip := false
	for i, t := range tokens {
		if skip {
			skip = false
			continue
		}
		if strings.HasPrefix(t, "-") {
			skip = valueFlags[t]
			continue
		}
		rest := append(append([]string{}, tokens[:i]...), tokens[i+1:]...)
		a, err := parseCertArgs(rest)
		return t, a, err
	}
	a, err := parseCertArgs(tokens)
	return "", a, err
}

func certIssue(a *certArgs) error {
	ca, err := certauth.LoadOrCreate(a.dir)
	if err != nil {
		return err
	}
	validity := time.Duration(a.years * float64(365*24*time.Hour))
	kind := "client"
	var pemCrt, pemKey []byte
	var serial *big.Int
	if a.server {
		kind = "server"
		if pemCrt, pemKey, serial, err = ca.IssueServerCert(certauth.SplitCSV(a.hosts), validity); err != nil {
			return err
		}
	} else {
		id := certauth.Identity{User: a.user, Groups: certauth.SplitCSV(a.groups), Roles: certauth.SplitCSV(a.roles)}
		if pemCrt, pemKey, serial, err = ca.IssueClientCert(id, validity); err != nil {
			return err
		}
	}
	if err := writeOut(a.outCrt, pemCrt, 0o644); err != nil {
		return err
	}
	if err := writeOut(a.outKey, pemKey, 0o600); err != nil {
		return err
	}
	fmt.Printf("issued %s cert serial=%s validity_years=%s (≤99)\n", kind, serial.Text(16), strconv.FormatFloat(a.years, 'f', -1, 64))
	if !a.server {
		if crt, lerr := certauth.LoadCertPEM(pemCrt); lerr == nil {
			fmt.Println("mapping: " + certauth.DescribeCert(crt)) // 映射规则留痕（CN/O/OU→user/groups/roles）
		}
	}
	return nil
}

func certRevoke(rv *certauth.Revocations, a *certArgs) error {
	if strings.TrimSpace(a.serial) == "" {
		return errors.New("cert revoke: -serial 必填")
	}
	serial, ok := new(big.Int).SetString(strings.TrimSpace(strings.TrimPrefix(a.serial, "0x")), 16)
	if !ok {
		return fmt.Errorf("cert revoke: serial %q 不可解析（期望十六进制）", a.serial)
	}
	if err := rv.Revoke(serial, a.reason); err != nil {
		return err
	}
	fmt.Printf("revoked serial=%s（服务端热读账本——即时生效）\n", strings.ToUpper(serial.Text(16)))
	return nil
}

func writeOut(path string, pemBytes []byte, mode os.FileMode) error {
	if path == "" {
		_, err := os.Stdout.Write(pemBytes)
		return err
	}
	return os.WriteFile(path, pemBytes, mode)
}
