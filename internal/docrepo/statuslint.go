package docrepo

import (
	"fmt"
	"regexp"
	"strings"
)

// selfStatusPatterns 匹配正文中自述文档状态的写法（例如「状态：待评审草稿」）。
// 状态由侧车与后端状态模型维护，不应写进文档正文；命中只给非阻断提示，不改写文档。
var selfStatusPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:文档|本文档|当前)?状态\s*[:：]\s*(?:待评审|草稿|参考|已停用|停用|生效|active|draft|reference|disabled)`),
	regexp.MustCompile(`(?i)(?:document\s+)?status\s*[:：]\s*(?:draft|reference|disabled|active)\b`),
	regexp.MustCompile(`(?i)本文档(?:当前)?(?:为|是)\s*(?:草稿|参考资料|参考|已停用)`),
}

// SelfStatusWarning reports a non-blocking warning when a document body
// describes its own lifecycle status. Frontmatter is skipped because the
// status lives in the sidecar, not in headings or prose.
func SelfStatusWarning(content []byte) string {
	body := string(content)
	if strings.HasPrefix(strings.TrimSpace(body), "---") {
		lines := strings.Split(body, "\n")
		for i := 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				body = strings.Join(lines[i+1:], "\n")
				break
			}
		}
	}
	for i, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		for _, pattern := range selfStatusPatterns {
			if hit := pattern.FindString(trimmed); hit != "" {
				return fmt.Sprintf("第 %d 行含状态自述「%s」——文档状态由侧车与后端维护，请勿在正文写入状态；本次仍按内容保存", i+1, hit)
			}
		}
	}
	return ""
}
