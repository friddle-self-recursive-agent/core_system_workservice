// Package yamldoc —— 「front-matter + markdown 正文」两段式对象原文的首文档切分。
//
// 为什么需要：本仓对象原文的约定形态是
//
//	---
//	apiVersion: core/v1
//	kind: ...
//	spec: ...
//	---
//	# 正文（markdown，可含 `cored: a: b` 这类非 YAML 行）
//
// 对整段做 yaml.Unmarshal 会被正文里的一行带冒号文本判死（`mapping values are not
// allowed in this context`），于是 spec 投影整体变空。2026-12-04 同一天在**两个模块**
// 各踩一次（proposal.Parse 丢 status 导致已批提案仍挂待办；sessionchat 知识内核丢声明），
// 所以把切分收成一个包，两处共用——不各写一份。
package yamldoc

import "bytes"

// FirstDocument 取首个 `---` 围栏内的文档；无围栏/未闭合=返回原文（旧形态行为不变）。
func FirstDocument(content []byte) []byte {
	lines := bytes.Split(content, []byte("\n"))
	start := -1
	for i, ln := range lines {
		trimmed := bytes.TrimSpace(ln)
		if bytes.Equal(trimmed, []byte("---")) {
			start = i
			break
		}
		if len(trimmed) > 0 && !bytes.HasPrefix(trimmed, []byte("#")) {
			break // 首个非空非围栏行=已在内容里，按整段解析
		}
	}
	if start < 0 {
		return content
	}
	for i := start + 1; i < len(lines); i++ {
		if bytes.Equal(bytes.TrimSpace(lines[i]), []byte("---")) {
			return bytes.Join(lines[start+1:i], []byte("\n"))
		}
	}
	return content // 只有起始围栏（旧形态）=按整段解析
}
