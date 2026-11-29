// human.go —— H7 界面人工评分（humanScore）与 Importance 合成/持久化补丁。
//
// 设计依据：rule/rule_ctx.md R-CTX-3/4/6、concepts/context.md §1.2③、
// R-DOC-6（侧车 human_score）。全系统分数统一 0–100；显式评分以最高锚定权重
// α_H=0.60 参与 Importance 合成，基础分权重 α_L=0.40；经验项 Δemp 尚无归因流
// 喂入索引（不冒充数据），本实现 α_E=0 并在注释留位。L0 宪法刚性保底 95。
//
// 写入口=对象详情点赞/点踩 → 既有 POST /v1/apply（三步闸门）落对象正文；
// 本文件 PatchHumanScore 是纯函数补丁器（可单测、幂等），web 侧同口径 JS 实现。
package contextidx

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

const (
	// AlphaBase / AlphaHuman：合成权重（α_L + α_H = 1；α_E=0=经验项缺席不冒充）。
	AlphaBase  = 0.40
	AlphaHuman = 0.60
	// L0Floor L0 宪法刚性保底（永不被挤出——R-CTX-4）。
	L0Floor = 95
)

var levelBaseline = map[string]int{"L0": 95, "L1": 80, "L2": 70, "L3": 40, "L4": 30}

// SynthesizeImportance 合成全局 Importance(B) ∈ [0,100]：
//
//	无人工评分 → clamp(base, floor(level), 100)（保持既有声明分，不发明改动）；
//	有人工评分 → clamp(round(α_L·base + α_H·human), floor(level), 100)。
//
// base 来自对象声明 importance（缺省时取 level 基准分）；human=显式 0–100 锚定分。
// 0 分是合法显式评分（与 nil=未评分严格区分）。
func SynthesizeImportance(base int, level string, human *int) int {
	if base < 0 {
		base = 0
	}
	if base > 100 {
		base = 100
	}
	if base == 0 {
		if v, ok := levelBaseline[strings.ToUpper(strings.TrimSpace(level))]; ok {
			base = v
		}
	}
	floor := 0
	if strings.EqualFold(strings.TrimSpace(level), "L0") {
		floor = L0Floor
	}
	val := float64(base)
	if human != nil {
		h := *human
		if h < 0 {
			h = 0
		}
		if h > 100 {
			h = 100
		}
		val = AlphaBase*float64(base) + AlphaHuman*float64(h)
	}
	out := int(math.Round(val))
	if out < floor {
		out = floor
	}
	if out > 100 {
		out = 100
	}
	return out
}

// frontLineRange 返回 frontmatter/yaml 元数据可写行区间 [start,end)：
// md `---` 围栏=去掉首尾围栏的行段；纯 yaml=全文（metadata 子块在同区间内）。
func frontLineRange(lines []string) (int, int) {
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		for i := 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				return 1, i
			}
		}
		return len(lines), len(lines) // 未闭合围栏=不写（坏对象由写路径拦）
	}
	return 0, len(lines)
}

var keyLineRe = regexp.MustCompile(`^(\s*)([A-Za-z_][A-Za-z0-9_]*)\s*:`)

// findKeyLine 在区间内找首个目标键行（别名任取；返回行号/缩进）。
func findKeyLine(lines []string, start, end int, keys ...string) (int, string, bool) {
	for i := start; i < end && i < len(lines); i++ {
		m := keyLineRe.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		for _, k := range keys {
			if m[2] == k {
				return i, m[1], true
			}
		}
	}
	return 0, "", false
}

// patchScalarLine 幂等写入标量行：命中别名即原地替换规范键；未命中则插在锚键之后
// （同缩进+2 空格）；锚键缺席插在区间首行。返回新行集。
func patchScalarLine(lines []string, start, end int, canonical string, aliases []string, value, anchor string) []string {
	idx, indent, found := findKeyLine(lines, start, end, aliases...)
	if found {
		lines[idx] = indent + canonical + ": " + value
		return lines
	}
	insert := start
	ind := ""
	if a, ai, ok := findKeyLine(lines, start, end, anchor); ok {
		insert = a + 1
		ind = ai + "  "
	}
	line := ind + canonical + ": " + value
	out := make([]string, 0, len(lines)+1)
	out = append(out, lines[:insert]...)
	out = append(out, line)
	out = append(out, lines[insert:]...)
	return out
}

// PatchHumanScore 把显式评分锚进对象正文（持久化载体的唯一改动点）：
// 只写 humanScore 键（幂等，重复写同值零漂移）；合成后的 importance 是读侧派生
// （ParseDoc/SynthesizeImportance），不写回声明分——否则二次解析会把合成值当基准再合成。
// 侧车 <name>.md.metadatainfo 由导出流程刷新（R-DOC-6 导出快照，不反向写权威正文）。
// score 越界=错误（0–100 标度红线）；comment 为可选人话说明，落 YAML 注释行。
func PatchHumanScore(content []byte, score int, comment string) ([]byte, error) {
	if score < 0 || score > 100 {
		return nil, fmt.Errorf("humanScore 越界（须 0–100 整数）: %d", score)
	}
	text := strings.ReplaceAll(string(content), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	start, end := frontLineRange(lines)
	if start >= end {
		return nil, fmt.Errorf("对象正文无 frontmatter/metadata 可写区（拒绝盲写正文）")
	}
	// 清掉旧的人话注释（避免重复堆叠）。
	kept := lines[:0]
	for _, ln := range lines {
		if strings.HasPrefix(strings.TrimSpace(ln), "# 人工评分：") {
			continue
		}
		kept = append(kept, ln)
	}
	lines = kept
	start, end = frontLineRange(lines)
	// 规范键写在元数据区顶层（md frontmatter 或 yaml 根层均可被 intIn 读到）；
	// anchor="" 不命中=插在区间首行。
	lines = patchScalarLine(lines, start, end, "humanScore", []string{"humanScore", "human_score"}, strconv.Itoa(score), "")
	start, end = frontLineRange(lines)
	if idx, ind, found := findKeyLine(lines, start, end, "humanScore"); found {
		if c := strings.TrimSpace(strings.ReplaceAll(comment, "\n", " ")); c != "" {
			out := make([]string, 0, len(lines)+1)
			out = append(out, lines[:idx]...)
			out = append(out, ind+"# 人工评分："+c)
			out = append(out, lines[idx:]...)
			lines = out
		}
	}
	return []byte(strings.Join(lines, "\n")), nil
}
