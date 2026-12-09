// conflictmarker.go —— issue #428 Apply 闸第 4 检查：git 冲突标记检测（R-ENG 律三诚实性
// ——不能把半成品当定稿）。
//
// 实证（#428）：core_design concepts/workflow.md 正文可见 `<<<<<<< HEAD` 冲突原文——修复
// 链合并/Apply 时未做冲突检测，把冲突原文当正文落稿（半成品冒充定稿，读者直接吃到
// `<<<<<<<`/`=======`/`>>>>>>>` 词面）。
//
// 词形（git merge 冲突原文口径，与 diff 冲突词面同源）：
//   - `<<<<<<<` 行 / `>>>>>>>` 行（行首恰 7 个 < 或 >，后随空格+分支名或行尾）——强信号，
//     任一出现即判冲突原文（合法 md 正文几乎不可能以 7 个尖括号起行）；
//   - `=======` 行（行首恰 7 个 =）——弱信号，仅当同文存在强信号时才计入（单独出现是
//     合法的 markdown setext 标题下划线，不误伤既有文档）。
//
// 闸位：docrepo.apply 白名单后、lint 前落库前——Apply/ApplySidecar 两条写路径（console
// 在线编辑 /v1/design-docs/apply 与草稿 fromDraft /v1/apply）共用同一闸，零第二写路径。
// 拒绝携词形可见（行号+原文行截断——「哪里冲突」可直接复盘），ErrConflictMarker 哨兵供
// 读面映射 400（与 LintError 同族：坏内容不落公开仓）。
package docrepo

import (
	"fmt"
	"regexp"
	"strings"
)

// ErrConflictMarker 落稿内容含未解决 git 冲突标记 → 400（词形可见——半成品不当定稿）。
var ErrConflictMarker = fmt.Errorf("docrepo: 落稿内容含未解决 git 冲突标记（<<<<<<< / ======= / >>>>>>> 原文——先解决冲突再落稿）")

// ConflictMarkerError 冲突标记检测命中（行号 1 起 + 原文行词形——拒绝可复盘）。
type ConflictMarkerError struct {
	Repo, Path string
	Markers    []ConflictMarkerLine
}

// ConflictMarkerLine 一处冲突标记命中。
type ConflictMarkerLine struct {
	Line int    `json:"line"` // 1 起行号
	Word string `json:"word"` // 命中词形（<<<<<<< / ======= / >>>>>>>）
	Text string `json:"text"` // 命中行原文（截断）
}

// Unwrap 哨兵挂链（读面 errors.Is(err, ErrConflictMarker) 映射 400 同族）。
func (e *ConflictMarkerError) Unwrap() error { return ErrConflictMarker }

func (e *ConflictMarkerError) Error() string {
	words := make([]string, 0, len(e.Markers))
	for _, m := range e.Markers {
		words = append(words, fmt.Sprintf("L%d:%s", m.Line, m.Word))
	}
	return ErrConflictMarker.Error() + fmt.Sprintf("（%s/%s：%s）", e.Repo, e.Path, strings.Join(words, " "))
}

// 行首恰 7 个标记字符、后随空格或行尾——git 冲突原文词形单点（<<<<<<< HEAD /
// ======= / >>>>>>> other-branch）。第 8 个字符若仍是同字符（如 8 个 = 的分隔线）不算
// ——git 冲突词形恰为 7 字符。
var (
	conflictMarkerStartRe = regexp.MustCompile(`^<{7}(?:\s|$)`)
	conflictMarkerSepRe   = regexp.MustCompile(`^={7}(?:\s|$)`)
	conflictMarkerEndRe   = regexp.MustCompile(`^>{7}(?:\s|$)`)
)

// conflictMarkerTextMax 命中行原文截断宽度（拒绝词形可见但不整行刷屏）。
const conflictMarkerTextMax = 80

// DetectConflictMarkers 落稿正文 git 冲突标记检测（纯函数零副作用）。命中=标记清单
// （行号 1 起），全绿=nil。判定口径见文件头（强信号独立成罪；======= 弱信号仅在
// 存在强信号时计入——不误伤 setext 标题线）。
func DetectConflictMarkers(content []byte) []ConflictMarkerLine {
	if len(content) == 0 {
		return nil
	}
	var out []ConflictMarkerLine
	strong := false
	sep := []ConflictMarkerLine{}
	for i, line := range strings.Split(string(content), "\n") {
		n := i + 1
		switch {
		case conflictMarkerStartRe.MatchString(line):
			strong = true
			out = append(out, markerLine(n, "<<<<<<<", line))
		case conflictMarkerEndRe.MatchString(line):
			strong = true
			out = append(out, markerLine(n, ">>>>>>>", line))
		case conflictMarkerSepRe.MatchString(line):
			sep = append(sep, markerLine(n, "=======", line))
		}
	}
	if strong {
		out = append(out, sep...) // 强信号在场——分隔线并入（完整冲突块三词形全可见）
		sortConflictMarkerLines(out)
	}
	return out
}

// sortConflictMarkerLines 命中清单按行号升序（词形可见按文序呈现——与 lint 违规同口径）。
func sortConflictMarkerLines(ms []ConflictMarkerLine) {
	for i := 1; i < len(ms); i++ {
		for j := i; j > 0 && ms[j].Line < ms[j-1].Line; j-- {
			ms[j], ms[j-1] = ms[j-1], ms[j]
		}
	}
}

// markerLine 一处命中（原文截断——词形可见不刷屏）。
func markerLine(n int, word, line string) ConflictMarkerLine {
	text := strings.ReplaceAll(line, "\t", "  ")
	if len(text) > conflictMarkerTextMax {
		text = text[:conflictMarkerTextMax]
	}
	return ConflictMarkerLine{Line: n, Word: word, Text: text}
}

// guardConflictMarkers Apply 写路径冲突标记闸（#428：lint 前——半成品在 lint/落库前即拒，
// 拒绝词形与 lint 同族可见）。命中=ConflictMarkerError。
func guardConflictMarkers(req ApplyRequest) error {
	if ms := DetectConflictMarkers(req.Content); len(ms) > 0 {
		return &ConflictMarkerError{Repo: req.Repo, Path: req.Path, Markers: ms}
	}
	return nil
}
