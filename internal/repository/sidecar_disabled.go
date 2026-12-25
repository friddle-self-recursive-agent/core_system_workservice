package repository

import "strings"

// SidecarDisabled 侧车停用标记只读投影（`disabled: true`——与 ReadSidecarMetadata 同一判据：
// 顶层键优先，其次 metadata 嵌套；YAML 布尔与 "true"/"yes"/"on" 同义）。缺席/空内容=false。
func SidecarDisabled(content string) bool {
	m, _ := ReadSidecarMetadata(content)
	return m.Disabled
}

// SetSidecarDisabled 侧车手术（纯函数）：顶层 `disabled:` 行置位；无此行则文末追加一个顶层键
// （列 0 起行自然终止上一块，其余行逐字不变）。返回 (新内容, 是否变化)——已是目标态=false。
func SetSidecarDisabled(content string, disabled bool) (string, bool) {
	entry := "disabled: false"
	if disabled {
		entry = "disabled: true"
	}
	lines := strings.Split(content, "\n")
	for i, ln := range lines {
		if !strings.HasPrefix(ln, "disabled:") { // 只认列 0 的顶层键（嵌套键有缩进）
			continue
		}
		if sidecarFlagValue(ln) == disabled {
			return content, false
		}
		lines[i] = entry
		return strings.Join(lines, "\n"), true
	}
	next := content
	if next != "" && !strings.HasSuffix(next, "\n") {
		next += "\n"
	}
	return next + entry + "\n", true
}

// sidecarFlagValue `disabled: <值> [# 注释]` 行的取值（与 ReadSidecarMetadata 同一判据）。
func sidecarFlagValue(line string) bool {
	raw := strings.TrimSpace(strings.TrimPrefix(line, "disabled:"))
	if i := strings.Index(raw, " #"); i >= 0 {
		raw = raw[:i]
	}
	return sidecarTruthy(strings.Trim(strings.TrimSpace(raw), `"'`))
}
