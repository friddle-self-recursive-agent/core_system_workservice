// session_writeback_derive.go —— #217 会话完成改动账生产面（装配器指令 → 宿主日志解析 →
// git 兜底）。committed 面的 wbRecordSessionWriteback 消费完成回执三词（FilesTouched/Verdict/
// Lessons）；宿主 service-session.mjs 目前只回传 decision/level——三词缺席时本文件负责把它们
// 从可验证事实面补齐，避免「结构化回写」在活体上零行：
//
//	① filesTouched：解析会话日志末尾的机读行（装配器 prompt 已声明格式）；缺席=git 分支
//	   agent/issue-<N> 相对 main 的真实 diff 兜底（记录实际提交面，不靠自由文本猜）；
//	② verdict：日志 verdict 行 → [decision:done|blocked] → 完成/失败状态；
//	③ lessons：日志 lessons 行（仓级教训，分号分隔）。
//
// 诚实纪律：日志缺席/占位词/零命中=该字段空（不编造）；git 不可用=无改动账；补齐失败只
// 注记（回写是记忆面非闸门）。
package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

const sessionDevRootDefault = "Project/self-recursive-agent"

// wbTailBytes 日志回读窗口（结论在尾部；避免整读长转录）。
const wbTailBytes = 256 << 10

// wbLineRe 机读回写行（容忍列表符号/中英文冒号/大小写；值取行尾）。
var wbLineRe = map[string]*regexp.Regexp{
	"files":   regexp.MustCompile(`(?i)^\s*[-*]?\s*files[_ ]?touched\s*[:：]\s*(.*)$`),
	"verdict": regexp.MustCompile(`(?i)^\s*[-*]?\s*verdict\s*[:：]\s*(.*)$`),
	"lessons": regexp.MustCompile(`(?i)^\s*[-*]?\s*lessons?\s*[:：]\s*(.*)$`),
}

// wbDecisionRe [decision:done]/[decision:blocked] 标记（宿主 completion 回传同源词形）。
var wbDecisionRe = regexp.MustCompile(`\[decision:([A-Za-z0-9_-]+)\]`)

// enrichSessionWriteback 完成回执三词缺席时从会话日志/git 补齐（返回拷贝，不改入参）。
func (b *serviceSpawnBridge) enrichSessionWriteback(rec workflow.TriggerRecord,
	spawnRec workflow.ServiceSpawnRecord, status string) workflow.TriggerRecord {
	if len(rec.FilesTouched) > 0 && strings.TrimSpace(rec.Verdict) != "" && len(rec.Lessons) > 0 {
		return rec // 回执已带全三词（未来宿主升级）——零翻转
	}
	logPath := strings.TrimSpace(spawnRec.LogPath)
	if logPath == "" {
		logPath = serviceLogPath(spawnRec, "")
	}
	files, verdict, lessons := parseWritebackConclusion(readWritebackTail(logPath, wbTailBytes))
	if len(rec.FilesTouched) == 0 {
		rec.FilesTouched = files
		if len(rec.FilesTouched) == 0 {
			// 日志零命中=git 真实分支 diff 兜底（只认本 run involved 的仓+issue 分支）。
			repoName, issue := involvedRepoAndIssue(rec.Involved)
			rec.FilesTouched = collectBranchTouchedFiles(sessionDevRoot(), repoName, issue)
		}
	}
	if strings.TrimSpace(rec.Verdict) == "" {
		if verdict == "" {
			verdict = normalizeWritebackVerdict(rec.Decision)
		}
		if verdict == "" {
			if status == workflow.SpawnFailed {
				verdict = "blocked"
			} else {
				verdict = "done"
			}
		}
		rec.Verdict = verdict
	}
	if len(rec.Lessons) == 0 {
		rec.Lessons = lessons
	}
	return rec
}

// parseWritebackConclusion 会话日志 → (filesTouched, verdict, lessons)。逐行扫描、最后出现
// 的回写行胜出（结论在提示词模板之后）；模板占位词丢弃（未替换不冒充真实改动）。
func parseWritebackConclusion(logText string) ([]string, string, []string) {
	var files, lessons []string
	verdict := ""
	for _, ln := range strings.Split(logText, "\n") {
		if m := wbLineRe["files"].FindStringSubmatch(ln); m != nil {
			if v := cleanWritebackValue(m[1]); !isWritebackPlaceholder(v) {
				files = splitWritebackItems(v, false)
			}
		}
		if m := wbLineRe["verdict"].FindStringSubmatch(ln); m != nil {
			if v := cleanWritebackValue(m[1]); v != "" && !isWritebackPlaceholder(v) {
				if nv := normalizeWritebackVerdict(v); nv != "" {
					verdict = nv
				}
			}
		}
		if m := wbLineRe["lessons"].FindStringSubmatch(ln); m != nil {
			if v := cleanWritebackValue(m[1]); v != "" && !isWritebackPlaceholder(v) {
				lessons = splitWritebackItems(v, true)
			}
		}
		if verdict == "" {
			if ms := wbDecisionRe.FindAllStringSubmatch(ln, -1); len(ms) > 0 {
				verdict = normalizeWritebackVerdict(ms[len(ms)-1][1])
			}
		}
	}
	if len(files) > 200 { // 有界：注入面不需要无限长
		files = files[:200]
	}
	if len(lessons) > 50 {
		lessons = lessons[:50]
	}
	return files, verdict, lessons
}

func cleanWritebackValue(v string) string {
	v = strings.TrimSpace(v)
	v = strings.Trim(v, "`\"'")
	return strings.TrimRight(strings.TrimSpace(v), "。；;")
}

// isWritebackPlaceholder 装配器 prompt 模板占位行（未替换不冒充真实改动——诚实缺席）。
func isWritebackPlaceholder(v string) bool {
	if v == "" {
		return true
	}
	if strings.ContainsAny(v, "<>") {
		return true
	}
	for _, w := range []string{"无改动", "无则留空", "仓内相对路径", "分号分隔", "逗号分隔"} {
		if strings.Contains(v, w) {
			return true
		}
	}
	return false
}

// splitWritebackItems 值 → 切片（JSON 数组优先；文件=逗号/分号分割，教训=分号优先——
// 教训正文可含逗号）。
func splitWritebackItems(v string, lessons bool) []string {
	if strings.HasPrefix(v, "[") {
		var arr []string
		if err := json.Unmarshal([]byte(v), &arr); err == nil {
			return trimWritebackItems(arr)
		}
	}
	var fields []string
	if lessons {
		fields = strings.FieldsFunc(v, func(r rune) bool { return r == ';' || r == '；' })
		if len(fields) <= 1 {
			fields = strings.Split(v, ",")
		}
	} else {
		fields = strings.FieldsFunc(v, func(r rune) bool {
			return r == ',' || r == '，' || r == ';' || r == '；' || r == ' '
		})
	}
	return trimWritebackItems(fields)
}

func trimWritebackItems(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(strings.Trim(s, "`\"'"))
		if s == "" || isWritebackPlaceholder(s) || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// normalizeWritebackVerdict done|blocked 归一（其他词=空——不臆造第三态）。
func normalizeWritebackVerdict(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "done", "success", "completed":
		return "done"
	case "blocked", "block", "failed", "failure":
		return "blocked"
	}
	return ""
}

// involvedRepoAndIssue Repository/<scope>/<repo>#<n> → (repo, n)；非 Repository 词形=空。
func involvedRepoAndIssue(involved string) (string, string) {
	s := strings.TrimSpace(involved)
	if !strings.HasPrefix(s, "Repository/") {
		return "", ""
	}
	s = strings.TrimPrefix(s, "Repository/")
	issue := ""
	if i := strings.Index(s, "#"); i >= 0 {
		issue = strings.TrimSpace(s[i+1:])
		s = s[:i]
	}
	repo := s
	if j := strings.LastIndex(s, "/"); j >= 0 {
		repo = s[j+1:]
	}
	return strings.TrimSpace(repo), issue
}

// sessionDevRoot 开发目录根（env CORE_SYSTEM_DEV_ROOT 优先；缺省
// ~/Project/self-recursive-agent，与 ServiceDesc 作业定义同词形）。
func sessionDevRoot() string {
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_DEV_ROOT")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, sessionDevRootDefault)
}

// readWritebackTail 读日志尾部窗口（缺席/空=空串；截断首行避免半行误解析）。
func readWritebackTail(path string, max int) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	size := st.Size()
	start := int64(0)
	if max > 0 && size > int64(max) {
		start = size - int64(max)
	}
	if _, err := f.Seek(start, 0); err != nil {
		return ""
	}
	buf := make([]byte, size-start)
	n, _ := f.Read(buf)
	s := string(buf[:n])
	if start > 0 {
		if i := strings.Index(s, "\n"); i >= 0 {
			s = s[i+1:]
		}
	}
	return s
}

// collectBranchTouchedFiles git 兜底：分支 agent/issue-<N> 相对 main 的真实改动文件清单。
func collectBranchTouchedFiles(devRoot, repo, issue string) []string {
	if strings.TrimSpace(devRoot) == "" || strings.TrimSpace(repo) == "" {
		return nil
	}
	dir := filepath.Join(devRoot, repo)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil
	}
	key := strings.TrimSpace(issue)
	if key == "" {
		return nil
	}
	candidates := []string{"agent/issue-" + key}
	if i := strings.LastIndex(key, ":"); i >= 0 {
		candidates = append(candidates, "agent/issue-"+key[i+1:])
	}
	for _, br := range candidates {
		out, err := exec.Command("git", "-C", dir, "diff", "--name-only", "main..."+br).Output()
		if err != nil {
			continue
		}
		files := trimWritebackItems(strings.Split(string(out), "\n"))
		if len(files) > 0 {
			return files
		}
		return nil // 分支在但零改动=空（不再试降级候选，避免串账）
	}
	return nil
}
