// sanitize.go —— R-PUB-1 内容脱敏闸（cmd/corectl publish 与 repository Exporter 共用）。
//
// 机械判定范围移植自设计仓 lint/personal-info.sh（R-PUB-1 checker）：
//   ① 内网/私网 IP（10.x / 192.168.x / 172.16-31.x，端口可选；白名单 127.0.0.1 / 0.0.0.0 /
//      255.255.255.255 / RFC5737 文档段）
//   ② 真实部署绝对路径（/root/、/home/<user>/）
//   ③ 邮箱地址
//   ④ 个人/内网域名与公司实例词（<yicoson-domain>|<listenall-domain>|<naslan-domain>|sybran）
// 判不准的留在 policy（R-TYPE-2）——本闸只拦机械可判形态；命中=对象/文件不上传不入公开树。

package repository

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// SanitizePathPattern 部署绝对路径脱敏词形单点声明（#400 律三：逐字重复收敛——
// approvaldiff/bind345、docrepo lint 此前各自手抄同一正则；新增词形只改本行）。
const SanitizePathPattern = `/root/|/home/[a-zA-Z0-9._-]+/`

// SanitizePathRe SanitizePathPattern 编译形（跨包引用单点）。
var SanitizePathRe = regexp.MustCompile(SanitizePathPattern)

// SanitizationFinding 单条脱敏发现（机械判定命中行）。
type SanitizationFinding struct {
	Rule    string // 规则点（IP地址/部署绝对路径/邮箱/个人标识）
	Excerpt string // 命中片段（截断）
}

var (
	sanitizeIPRe   = regexp.MustCompile(`(?:\d{1,3}\.){3}\d{1,3}`)
	sanitizePathRe = SanitizePathRe
	sanitizeEmailRe = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	sanitizeIdentRe = regexp.MustCompile(`yicoson\.cn|listenall\.cn|naslan\.friddle\.me|sybran`)

	sanitizeIPWhitelist = map[string]bool{
		"127.0.0.1": true, "0.0.0.0": true, "255.255.255.255": true,
		"192.0.2.x": true, "198.51.100.x": true, "203.0.113.x": true, // RFC5737 文档段
	}
)

// sanitizeIPAllowed RFC5737 文档段与回环地址是合规示例，不拦；其余私网/内网段命中。
func sanitizeIPAllowed(ip string) bool {
	if sanitizeIPWhitelist[ip] {
		return true
	}
	for _, p := range []string{"192.0.2.", "198.51.100.", "203.0.113."} {
		if strings.HasPrefix(ip, p) {
			return true
		}
	}
	octets := strings.Split(ip, ".")
	if len(octets) != 4 {
		return true // 非 IPv4 四段（如版本号 1.2.3.4 边界）——不判私网只判白名单，宽松放行
	}
	a, err1 := strconv.Atoi(octets[0])
	b, err2 := strconv.Atoi(octets[1])
	if err1 != nil || err2 != nil {
		return true
	}
	private := a == 10 || (a == 192 && b == 168) || (a == 172 && b >= 16 && b <= 31)
	return !private
}

// SanitizeContent 扫描内容字节，返回脱敏发现（空=干净，可发布）。
func SanitizeContent(content []byte) []SanitizationFinding {
	var out []SanitizationFinding
	add := func(rule, excerpt string) {
		if len(excerpt) > 120 {
			excerpt = excerpt[:120]
		}
		out = append(out, SanitizationFinding{Rule: rule, Excerpt: excerpt})
	}
	for _, m := range sanitizeIPRe.FindAllString(string(content), -1) {
		if !sanitizeIPAllowed(m) {
			add("IP地址", m)
		}
	}
	for _, m := range sanitizePathRe.FindAllString(string(content), -1) {
		add("部署绝对路径", m)
	}
	for _, m := range sanitizeEmailRe.FindAllString(string(content), -1) {
		add("邮箱", m)
	}
	for _, m := range sanitizeIdentRe.FindAllString(string(content), -1) {
		add("个人标识/公司词", m)
	}
	return out
}

// SanitizeContentClean 便捷判定：内容是否通过脱敏闸。
func SanitizeContentClean(content []byte) bool {
	return len(SanitizeContent(content)) == 0
}

// LogSanitizationFindings 向 stderr 打印发现行（装配锚可见——导出/发布跳过必留痕）。
func LogSanitizationFindings(target string, findings []SanitizationFinding) {
	for _, f := range findings {
		fmt.Fprintf(os.Stderr, "sanitize: 跳过 %s（命中 %s：%s）\n", target, f.Rule, f.Excerpt)
	}
}
