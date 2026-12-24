package docalign

import (
	"regexp"
	"slices"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

var factLine = regexp.MustCompile(`^([A-Za-z一-鿿][A-Za-z0-9一-鿿._-]{1,39})\s*[:：=]\s*([^\r\n]{1,100})$`)
var placeholder = regexp.MustCompile(`(?i)^(?:TODO|TBD|待补充|待填写|待完善|暂无内容|此处略)[。.…！!]*$`)
var historyHeading = regexp.MustCompile(`(?i)^(?:修订历史|变更历史|更新历史|历史记录|历史版本|版本历史|修订记录|修改记录|更新记录|变更记录|变更日志|更新日志|历史|changelog|revision history|change log)$`)
var verdictHeading = regexp.MustCompile(`(?i)^(?:裁决|裁决记录|裁决历史|裁决结果|决策记录|仲裁记录|verdicts?|decision log)$`)

type bodyInfo struct {
	body, title            string
	boundary, substantive  bool
	checklist, needsSource bool
	headings, fixes        []string
	facts                  []Fact
}

func (s Scheme) excluded(title string) string {
	if s.Has("noHistory") && historyHeading.MatchString(title) {
		return "noHistory"
	}
	if s.Has("noVerdicts") && verdictHeading.MatchString(title) {
		return "noVerdicts"
	}
	return ""
}

// Only top-level Markdown nodes are candidates for deletion. A heading inside
// a code example, quotation or list must never start a removal range.
func (s Scheme) inspect(body string) bodyInfo {
	var info bodyInfo
	src := []byte(body)
	root := goldmark.DefaultParser().Parse(text.NewReader(src))
	last, skip := 0, 0
	var out strings.Builder
	var previous string
	remove := func(rule string, start, end int) {
		out.WriteString(body[last:start])
		last = end
		if !slices.Contains(info.fixes, rule) {
			info.fixes = append(info.fixes, rule)
		}
	}
	for n := root.FirstChild(); n != nil; n = n.NextSibling() {
		if h, ok := n.(*ast.Heading); ok && h.Lines().Len() > 0 {
			if skip != 0 && h.Level > skip {
				continue
			}
			start := strings.LastIndexByte(body[:h.Lines().At(0).Start], '\n') + 1
			title := strings.TrimSpace(string(h.Text(src)))
			if skip != 0 {
				last = start
				skip = 0
			}
			if h.Level == 1 && info.title == "" {
				info.title = title
			}
			if rule := s.excluded(title); rule != "" && (h.Level > 1 || n != root.FirstChild()) {
				remove(rule, start, start)
				skip = h.Level
				continue
			}
			if title == "职责边界" || title == "文档边界" || title == "范围与边界" || title == "范围" || title == "系统边界" {
				info.boundary = true
			}
			if h.Level > 1 && title != "" && !slices.Contains([]string{"职责边界", "检查要点", "项目核对项"}, title) {
				info.headings = append(info.headings, title)
			}
			previous = ""
			continue
		}
		if skip != 0 {
			continue
		}
		if p, ok := n.(*ast.Paragraph); ok && p.Lines().Len() > 0 {
			lines := p.Lines()
			first, end := lines.At(0).Start, lines.At(lines.Len()-1).Stop
			start := strings.LastIndexByte(body[:first], '\n') + 1
			if i := strings.IndexByte(body[end:], '\n'); i >= 0 && (end == 0 || body[end-1] != '\n') {
				end += i + 1
			}
			raw := strings.TrimSpace(body[start:end])
			label := strings.Trim(raw, "* ")
			rule := ""
			if s.Has("concise") && (placeholder.MatchString(label) || (raw == previous && len([]rune(raw)) > 5)) {
				rule = "concise"
			}
			if key, _, ok := strings.Cut(strings.Replace(label, "：", ":", 1), ":"); ok && lines.Len() == 1 {
				if r := s.excluded(strings.Trim(key, "* ")); r != "" {
					rule = r
				}
			}
			if rule != "" {
				remove(rule, start, end)
				continue
			}
			previous = raw
			if strings.HasPrefix(raw, "**文档边界**") || strings.HasPrefix(raw, "文档边界：") {
				info.boundary = true
				continue
			}
			if s.Has("consistency") {
				for _, line := range strings.Split(raw, "\n") {
					if m := factLine.FindStringSubmatch(strings.Trim(line, "* \r")); m != nil && !strings.HasPrefix(m[2], "//") {
						info.facts = append(info.facts, Fact{Key: m[1], Value: strings.TrimSpace(m[2]), Line: strings.TrimSpace(line)})
					}
				}
			}
		} else {
			previous = ""
		}
		info.substantive = true
	}
	if skip == 0 {
		out.WriteString(body[last:])
	}
	info.body = out.String()
	return info
}

func addBoundary(body, boundary string) string {
	first, tail, ok := strings.Cut(body, "\n")
	if !strings.HasPrefix(strings.TrimSpace(first), "# ") {
		return "**文档边界**　" + boundary + "\n\n" + body
	}
	if !ok {
		tail = ""
	}
	return first + "\n\n**文档边界**　" + boundary + "\n\n" + strings.TrimLeft(tail, "\r\n")
}

// A generated checklist is not evidence for another checklist. Recognize the
// configured block only when there is no authored material before it.
func (t Requirement) checklist() string {
	return "## 检查要点\n\n- " + strings.Join(t.Checks, "\n- ") + "\n"
}

func (s Scheme) identifyChecklist(t Requirement, info *bodyInfo) {
	if t.Type == "" || !s.Has("complete") {
		return
	}
	prefix, rest, found := strings.Cut(strings.ReplaceAll(info.body, "\r\n", "\n"), "\n"+t.checklist())
	if !found || s.inspect(prefix).substantive {
		return
	}
	rest = strings.TrimSpace(rest)
	info.needsSource = rest == ""
	info.checklist = info.needsSource || strings.HasPrefix(rest, "## 项目核对项\n")
}
