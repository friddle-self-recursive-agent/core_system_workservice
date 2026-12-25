// error_sanitize.go —— #347 错误响应脱敏（内部存储细节不透出）。
//
// 约束：
//   - HTTP 错误响应（code >= 400）不得透出数据库表名/列名/SQL/驱动错误码（如 rt_run_records、
//     Error 1054 (42S22)、Unknown column、SQLITE_）、git 命令输出与仓路径（git rev-parse、
//     fatal:、exit status）、宿主文件系统绝对路径（如系统/用户根目录绝对路径）
//     或数据库连接串（DSN）。
//   - 原始完整错误保留在服务端日志（log.Printf），便于运维排查；对外只回脱敏后的安全提示。
package apiserver

import (
	"log"
	"net/http"
	"regexp"
	"strings"
)

// hostPathCoreRe 宿主文件系统绝对路径核心形态（#400 律三单点：本文件两处（泄露判定
// 带边界前缀 / 剥离替换裸核）此前逐字手抄同一正则——新增根目录词只改本行）。
var hostPathCoreRe = regexp.MustCompile(`/(?:home|root|var|tmp|etc|opt|srv|usr|data|mnt|Users)/[^\s）)」】"',;]+`)

var (
	// internalLeakRes 命中任一模式即视作含内部存储/命令/路径细节，对外响应必须脱敏。
	internalLeakRes = []*regexp.Regexp{
		// MariaDB/MySQL/SQLite 驱动错误码与典型 SQL 错误形态
		regexp.MustCompile(`Error\s+\d{4}\s*\([0-9A-Z]{5}\)`),
		regexp.MustCompile(`(?i)\b(SQLSTATE|Unknown column|Unknown table|no such table|no such column|SQLITE_[A-Z_]+|database is locked|syntax error near)\b`),
		regexp.MustCompile(`(?i)\b(SELECT|INSERT\s+INTO|UPDATE\s+\w+\s+SET|DELETE\s+FROM|ALTER\s+TABLE|CREATE\s+TABLE)\b`),
		regexp.MustCompile(`(?i)\b(E11000 duplicate key|server selection error|MongoServerError|mongo: |WriteConflict|TransientTransactionError)\b`),
		// 运行态/审计内部表名与存储包前缀
		regexp.MustCompile(`\b(rt_run_records|rt_trigger_records|rt_delivery_records|rt_wake_records|rt_dispatch_records|rt_service_spawns|rt_intake_sessions)\b`),
		regexp.MustCompile(`\b(runtimestore|opslog):`),
		// git 命令输出与 stderr
		regexp.MustCompile(`(?i)\bgit\s+(rev-parse|cat-file|ls-tree|status|add|commit|log|show|diff|checkout)\b`),
		regexp.MustCompile(`(?i)\bfatal:\s*(not a git repository|path\b|bad revision|ambiguous argument)`),
		regexp.MustCompile(`\bexit status \d+\b`),
		// 宿主文件系统绝对路径（排除 /v1/、/static/、/console、/healthz、/#/ 等公开 HTTP 路径）
		// #400 单点：核心形态=hostPathCoreRe 同源（此处仅加词边界前缀复合）。
		regexp.MustCompile(`(?:^|[\s（(「【"'=:,])` + hostPathCoreRe.String()),
		// 数据库连接串 / DSN
		regexp.MustCompile(`@tcp\([^)]+\)|(?:mysql|mariadb|mongodb(?:\+srv)?|postgres|postgresql|sqlite)://[^\s]+`),
	}
	// parenthesizedDetailRe 用于 4xx 场景定向剥离尾部括号内的命令/存储原始输出，保留业务主句。
	parenthesizedDetailRe = regexp.MustCompile(`（[^（）]*）|\([^()]*\)`)
	// hostPathStripRe 替换残留宿主绝对路径（#400：=hostPathCoreRe 同源单点）。
	hostPathStripRe = hostPathCoreRe
)

// hasInternalLeak 判定错误文案是否包含内部存储/DB/git/宿主路径细节。
func hasInternalLeak(msg string) bool {
	for _, re := range internalLeakRes {
		if re.MatchString(msg) {
			return true
		}
	}
	return false
}

// sanitizeAPIError 对外错误文案脱敏：无内部细节命中原样返回；命中时原始全文落服务端日志，
// 对外返回脱敏后的可读文案（500 只保留无泄露前缀或泛化内部错误，4xx 剥离含泄露括号段/路径）。
func sanitizeAPIError(code int, msg string) string {
	if msg == "" || !hasInternalLeak(msg) {
		return msg
	}
	log.Printf("[apiserver] redacted internal error detail (http %d): %s", code, msg)
	// 500 内部服务错误：只保留第一个冒号前的纯业务前缀（且自身无泄露），不回传底层存储/SQL 详情。
	if code == http.StatusInternalServerError || (code > 500 && code != http.StatusNotImplemented && code != http.StatusBadGateway && code != http.StatusServiceUnavailable) {
		if prefix := cleanErrorPrefix(msg); prefix != "" && !hasInternalLeak(prefix) {
			return prefix
		}
		return "内部服务错误"
	}
	// 4xx / 501 / 502 / 503：剥离含内部泄露的括号附加段（如 docrepo 的 `（git rev-parse ...）`）。
	cleaned := msg
	for range 3 {
		next := parenthesizedDetailRe.ReplaceAllStringFunc(cleaned, func(seg string) string {
			if hasInternalLeak(seg) {
				return ""
			}
			return seg
		})
		if next == cleaned {
			break
		}
		cleaned = next
	}
	cleaned = strings.TrimSpace(hostPathStripRe.ReplaceAllString(cleaned, "<path>"))
	if cleaned != "" && !hasInternalLeak(cleaned) {
		return cleaned
	}
	if prefix := cleanErrorPrefix(msg); prefix != "" && !hasInternalLeak(prefix) {
		return prefix
	}
	return safeStatusFallback(code)
}

func cleanErrorPrefix(msg string) string {
	idx := -1
	for _, sep := range []string{": ", "：", "（"} {
		if i := strings.Index(msg, sep); i > 0 && (idx < 0 || i < idx) {
			idx = i
		}
	}
	if idx <= 0 {
		return ""
	}
	p := strings.TrimSpace(msg[:idx])
	// 排除纯内部包名前缀（如 "runtimestore" / "opslog"）。
	switch strings.ToLower(p) {
	case "runtimestore", "opslog", "sql", "mysql", "mariadb", "mongodb", "mongo", "sqlite", "git":
		return ""
	}
	return p
}

func safeStatusFallback(code int) string {
	switch code {
	case http.StatusBadRequest:
		return "请求参数不合法"
	case http.StatusUnauthorized:
		return "unauthorized"
	case http.StatusForbidden:
		return "禁止访问"
	case http.StatusNotFound:
		return "资源不存在"
	case http.StatusConflict:
		return "资源冲突"
	case http.StatusServiceUnavailable:
		return "服务暂不可用"
	default:
		return "内部服务错误"
	}
}

// sanitizeErrorPayload 对 writeJSON 的错误载荷（code >= 400）做浅拷贝脱敏，不改写调用方 map。
func sanitizeErrorPayload(code int, payload any) any {
	if code < http.StatusBadRequest || payload == nil {
		return payload
	}
	switch m := payload.(type) {
	case map[string]any:
		raw, ok := m["error"].(string)
		if !ok || !hasInternalLeak(raw) {
			return payload
		}
		cp := make(map[string]any, len(m))
		for k, v := range m {
			cp[k] = v
		}
		cp["error"] = sanitizeAPIError(code, raw)
		return cp
	case map[string]string:
		raw, ok := m["error"]
		if !ok || !hasInternalLeak(raw) {
			return payload
		}
		cp := make(map[string]string, len(m))
		for k, v := range m {
			cp[k] = v
		}
		cp["error"] = sanitizeAPIError(code, raw)
		return cp
	default:
		return payload
	}
}
