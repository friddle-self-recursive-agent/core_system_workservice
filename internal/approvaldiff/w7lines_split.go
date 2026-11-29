// w7lines_split.go —— #100 R-UX-12 / R-ENG-11「LLM 生成内容分行律」的后处理 splitter。
//
// 背景（活体）：任务 self-recursive-core/concept-visibility-20261126 的结果注记把
// 22 项销项、3 个提交 sha、4 类验证、2 条路径与 1 条待办全拼在一行；pre-wrap 只折行
// 不分条。本文件给「LLM 输出落用户可见面之前」提供确定性机械拆分（不改语义、不删内容）：
//
//   - 一项一行：按枚举序号（1. / （1） / ① / - ）、分号（中文/英文）、顿号连接的
//     多个事项、引用串（" / " 分隔的 sha / URL 编码键 / repo#n / 路由）拆行；
//   - 分类分段：保留原文空行（\n\n），不擅自合并段落；
//   - 长度兜底：单行超过 120 rune 时在句读/空格处再切；
//   - 幂等：已分行的文本再跑一次零翻转（各阶段只在「行内」找标记，行首标记不拆）；
//   - 空/单事项零翻转：空串返回空串；无标记的单个事项原样返回。
//
// 本文件只做文本形态处理：不负责提示词注入（w6rule_inject 既有面）、不负责 UI chip
// 路由（引用在句内时只分行不伪造可点链接——那属于 screens 层）。调用方可在任意 LLM
// 输出写库/上屏前调用 SplitLines；NeedsLineSplit 供 UI「建议分行」提示与 lint 使用。
package approvaldiff

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// w7MaxLineRunes R-UX-12 §5 单行长度兜底阈值。
const w7MaxLineRunes = 120

var (
	// 枚举序号词形：1. / 1) / 1、/ （1） / (1) / ①..⑳；行内出现且前文是分隔符才拆。
	w7EnumRE = regexp.MustCompile(`(?:\d{1,2}[.)、]|[（(]\d{1,2}[）)]|[①②③④⑤⑥⑦⑧⑨⑩])`)
	// 引用词形：commit sha / URL 编码键 / #/task 深链 / Repository<repo>#n / http(s) / /v1/路由。
	w7RefRE = regexp.MustCompile(`(?:[0-9a-fA-F]{7,40}|[A-Za-z][A-Za-z0-9_.-]*%2F[A-Za-z0-9_.%+-]+|#/task/[A-Za-z0-9_.%+-]+|[A-Za-z][A-Za-z0-9_.-]*/[A-Za-z0-9_.-]+#[0-9]+|https?://[^ ]+|/v1/[A-Za-z0-9_/-]+)`)
)

// SplitLines 把一段 LLM 输出拆成「一项一行」；幂等、空串与单事项零翻转。
// 返回文本以 \n 连接；原文空行（分类分段）保留，首尾空行去掉。
func SplitLines(raw string) string {
	norm := strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	if strings.TrimSpace(norm) == "" {
		return ""
	}
	var out []string
	for _, para := range strings.Split(norm, "\n") {
		if strings.TrimSpace(para) == "" {
			if len(out) > 0 && out[len(out)-1] != "" {
				out = append(out, "")
			}
			continue
		}
		items := []string{strings.TrimSpace(para)}
		for _, stage := range []func(string) []string{w7SplitSemi, w7SplitEnum, w7SplitDunhao, w7SplitRefRun, w7SplitLong} {
			var next []string
			for _, item := range items {
				next = append(next, stage(item)...)
			}
			items = next
		}
		out = append(out, items...)
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

// NeedsLineSplit 机械判定「一段墙」：行内分号 ≥2 / 行内枚举序号 / 顿号 ≥2 /
// 行超 120 rune / 多引用串被 " / " 串成一行。供「建议分行」提示与 lint 使用。
func NeedsLineSplit(raw string) bool {
	norm := strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	for _, line := range strings.Split(norm, "\n") {
		if strings.Count(line, "；")+strings.Count(line, ";") >= 2 ||
			len(w7EnumCuts(line)) > 0 ||
			strings.Count(line, "、") >= 2 ||
			utf8.RuneCountInString(line) > w7MaxLineRunes ||
			(len(w7RefRE.FindAllStringIndex(line, -1)) >= 2 && strings.Contains(line, " / ")) {
			return true
		}
	}
	return false
}

// w7TrimItems 去空项与首尾空白（保留语义词形，只清理分隔符留下的壳）。
func w7TrimItems(parts []string) []string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

// w7SplitSemi 分号拆行（规则 4：分号不替代换行）。
func w7SplitSemi(s string) []string {
	if !strings.ContainsAny(s, "；;") {
		return []string{s}
	}
	var parts []string
	start := 0
	for i, r := range s {
		if r == '；' || r == ';' {
			parts = append(parts, s[start:i])
			start = i + utf8.RuneLen(r)
		}
	}
	parts = append(parts, s[start:])
	return w7TrimItems(parts)
}

// w7EnumCuts 找「行内」枚举序号的切点；行首序号与句中孤立数字不算（幂等关键）。
func w7EnumCuts(s string) []int {
	var cuts []int
	for _, loc := range w7EnumRE.FindAllStringIndex(s, -1) {
		if loc[0] == 0 {
			continue // 行首已是独立条目的开头——不再拆
		}
		// 序号词形均为 ASCII 边界字符；按 rune 取前一个字符（中文标点占多字节）。
		prev := []rune(s[:loc[0]])
		if len(prev) == 0 {
			continue
		}
		switch prev[len(prev)-1] {
		case ' ', '\t', '；', ';', '。', '，', ',', ':', '：', '(', '（':
			cuts = append(cuts, loc[0])
		}
	}
	return cuts
}

// w7SplitEnum 按枚举序号拆行，序号本身保留在行首（如 "2. 验证：..."）。
func w7SplitEnum(s string) []string {
	cuts := w7EnumCuts(s)
	if len(cuts) == 0 {
		return []string{s}
	}
	parts := []string{s[:cuts[0]]}
	for i, cut := range cuts {
		parts = append(parts, s[cut:w7NextCut(cuts, i, len(s))])
	}
	return w7TrimItems(parts)
}

func w7NextCut(cuts []int, i, end int) int {
	if i+1 < len(cuts) {
		return cuts[i+1]
	}
	return end
}

// w7SplitDunhao 顿号拆行：仅在「多项」（≥2 个顿号）或带标签/引用的键值串时拆，
// 避免把 "红、橙、黄" 这类紧密并列词误切成三行（单事项零翻转）。
func w7SplitDunhao(s string) []string {
	if !strings.Contains(s, "、") {
		return []string{s}
	}
	n := strings.Count(s, "、")
	labeled := strings.ContainsAny(s, "=:：") || len(w7RefRE.FindAllStringIndex(s, -1)) > 0
	if n < 3 && !labeled {
		return []string{s}
	}
	body := s
	prefix := ""
	suffix := ""
	open := strings.IndexAny(s, "（(")
	close := strings.LastIndexAny(s, "）)")
	if open >= 0 && close > open && strings.Contains(s[open:close], "、") {
		prefix = strings.TrimSpace(s[:open])
		suffix = strings.TrimSpace(s[close+len("）"):])
		body = s[open+len("（") : close]
	}
	parts := w7TrimItems(strings.Split(body, "、"))
	out := make([]string, 0, len(parts)+2)
	if prefix != "" {
		out = append(out, prefix)
	}
	out = append(out, parts...)
	if suffix != "" {
		out = append(out, suffix)
	}
	return out
}

// w7SplitRefRun 引用串逐条一行：一条里出现 ≥2 个引用且用 " / " 连接（可带括号包裹）
// 时，外层说明独占一行、每个引用条目各占一行；单个引用内联不硬拆（避免句子断裂）。
func w7SplitRefRun(s string) []string {
	if len(w7RefRE.FindAllStringIndex(s, -1)) < 2 || !strings.Contains(s, " / ") {
		return []string{s}
	}
	body := s
	prefix := ""
	suffix := ""
	open := strings.IndexAny(s, "（(")
	close := strings.LastIndexAny(s, "）)")
	if open >= 0 && close > open && strings.Contains(s[open:close], " / ") {
		prefix = strings.TrimSpace(s[:open])
		suffix = strings.TrimSpace(s[close+len("）"):])
		body = s[open+len("（") : close]
	}
	parts := w7TrimItems(strings.Split(body, " / "))
	out := make([]string, 0, len(parts)+2)
	if prefix != "" {
		out = append(out, prefix)
	}
	out = append(out, parts...)
	if suffix != "" {
		out = append(out, suffix)
	}
	return out
}

// w7SplitLong 长度兜底：>120 rune 的行在句读（。！？，,）或空格处续行；
// 单 token 超长且无切点则保留原样（宁可超长不造语义断点）。
func w7SplitLong(s string) []string {
	if utf8.RuneCountInString(s) <= w7MaxLineRunes {
		return []string{s}
	}
	var out []string
	var b strings.Builder
	n := 0
	for _, r := range s {
		b.WriteRune(r)
		n++
		if (r == '。' || r == '！' || r == '？' || r == '，' || r == ',') && n >= 40 {
			out = append(out, strings.TrimSpace(b.String()))
			b.Reset()
			n = 0
		} else if n >= w7MaxLineRunes && (r == ' ' || r == '，' || r == ',') {
			out = append(out, strings.TrimSpace(b.String()))
			b.Reset()
			n = 0
		}
	}
	if t := strings.TrimSpace(b.String()); t != "" {
		out = append(out, t)
	}
	return w7TrimItems(out)
}
