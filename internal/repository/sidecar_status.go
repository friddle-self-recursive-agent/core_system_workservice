package repository

import "strings"

// SidecarStatus 侧车文档状态只读投影（`status: active|reference`）。
// 顶层键优先，其次 metadata 嵌套；未知/缺席返回空串（调用方按缺省 active 处理）。
func SidecarStatus(content string) string {
	m, _ := ReadSidecarMetadata(content)
	return m.Status
}

// SetSidecarStatus 侧车手术（纯函数）：顶层 `status:` 行置位（active|reference）；
// 无此行则文末追加一个顶层键，其余行逐字不变。返回 (新内容, 是否变化)。
// 该字段与 disabled 相互独立：停用时也保留原 active/reference 状态，恢复后自然还原。
func SetSidecarStatus(content, status string) (string, bool) {
	status = normalizeSidecarStatus(status)
	if status == "" {
		return content, false
	}
	entry := "status: " + status
	lines := strings.Split(content, "\n")
	for i, ln := range lines {
		if !strings.HasPrefix(ln, "status:") { // 只认列 0 的顶层键（嵌套键有缩进）
			continue
		}
		if sidecarStatusValue(ln) == status {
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

func normalizeSidecarStatus(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "active":
		return "active"
	case "reference":
		return "reference"
	}
	return ""
}

// sidecarStatusValue 解析 `status: <值> [# 注释]` 行的取值。
func sidecarStatusValue(line string) string {
	raw := strings.TrimSpace(strings.TrimPrefix(line, "status:"))
	if i := strings.Index(raw, " #"); i >= 0 {
		raw = raw[:i]
	}
	return normalizeSidecarStatus(strings.Trim(strings.TrimSpace(raw), `"'`))
}

// SidecarDocScope 文档范围元数据（docScope/documentScope/scope；与版本/状态正交）。
func SidecarDocScope(content string) string {
	m, _ := ReadSidecarMetadata(content)
	return m.DocScope
}

// SidecarEnvironments 环境关联元数据（environment/environments）。
func SidecarEnvironments(content string) []string {
	m, _ := ReadSidecarMetadata(content)
	return m.Environments
}
