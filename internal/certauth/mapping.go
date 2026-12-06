// mapping.go —— #269 证书→主体映射规则（k8s 词形：CN=user、O=groups、OU=roles）。
// 规则恒定且在签发与校验两侧同形编码——留痕=每次握手映射打一行结构化 stderr 审计。
package certauth

import (
	"crypto/x509"
	"fmt"
	"log"
	"strings"
)

// MapCertToSubject 证书→(user, groups, roles)。规则（k8s client cert 同款）：
//
//	CN (CommonName)      → user
//	O  (Organization)    → groups（organizations/groups 词形）
//	OU (OrganizationalUnit) → roles
//
// 服务端只信 CA 验过的证书——CN/O/OU 由 CA 签发面写入，客户端不可伪造（与
// X-Core-Subject 自声明头的本质差异：头可由任何直连方断言，证书字段被 CA 私钥锚定）。
func MapCertToSubject(crt *x509.Certificate) (user string, groups, roles []string) {
	user = strings.TrimSpace(crt.Subject.CommonName)
	groups = cleanAll(crt.Subject.Organization)
	roles = cleanAll(crt.Subject.OrganizationalUnit)
	return user, groups, roles
}

// AuditMap 映射留痕（结构化 stderr 行——CN/OU→user/roles 映射规则可审计，issue #269 验收词）。
func AuditMap(serialHex string, user string, groups, roles []string) {
	log.Printf("certauth: client-cert subject mapping serial=%s cn->user=%q o->groups=%v ou->roles=%v", serialHex, user, groups, roles)
}

// DescribeCert 调试词形（cert show CLI）。
func DescribeCert(crt *x509.Certificate) string {
	user, groups, roles := MapCertToSubject(crt)
	return fmt.Sprintf("serial=%s user=%q groups=%v roles=%v notAfter=%s revoked=见吊销账本",
		serialToHex(crt.SerialNumber), user, groups, roles, crt.NotAfter.UTC().Format("2006-01-02T15:04:05Z"))
}

func cleanAll(in []string) []string {
	out := []string{}
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}
