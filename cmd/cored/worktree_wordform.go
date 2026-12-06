// worktree_wordform.go —— #291 根因④：宿主 job 要求 worktrees/issue-<N>（整型）而 ref:*
// 伪键（cluster:<surface>:<key> / ref:<…> 等词形）生成不可能指令——judge 给非整型键时作业
// 文本指向不存在目录，会话诚实 blocked 空转。修法=词形单点：整型键保持既有 issue-<N> 词形
// （存量簇/回评/审计零翻转）；非整型键改 worktrees/ref-<键>（消毒冒号与斜杠——目录名安全）。
// clusterDirective 与 ops 桥 audit worktree 精化（opsRunBridge）同源切换，任何写死词形的新
// 调用点一律走本单点。
package main

import "strings"

// worktreeLeafWordForm 键 → worktree 目录叶词形（单点）：整型=issue-<N>（既有词形零翻转）；
// 非整型=ref-<消毒键>（#291 根因④——ref:* 伪键不再生成不可能指令）。空键=空串（诚实缺席）。
func worktreeLeafWordForm(key string) string {
	k := strings.TrimSpace(key)
	if k == "" {
		return ""
	}
	digits := k
	for _, ch := range k {
		if ch < '0' || ch > '9' {
			digits = ""
			break
		}
	}
	if digits != "" {
		return "issue-" + digits
	}
	k = strings.TrimPrefix(k, "ref:") // ref:* 伪键剥前缀——避免 ref-ref- 重复词形
	var b strings.Builder
	for _, ch := range k {
		if ch == ':' || ch == '/' || ch == '\\' || ch == ' ' {
			b.WriteByte('-') // 目录名消毒：冒号/斜杠/空白归一为连字符
			continue
		}
		b.WriteRune(ch)
	}
	return "ref-" + b.String()
}

// worktreeWordForm 键 → worktree 相对路径词形（宿主 job 指令与 ops 桥 audit 精化同源）。
func worktreeWordForm(key string) string {
	if leaf := worktreeLeafWordForm(key); leaf != "" {
		return "worktrees/" + leaf
	}
	return ""
}

// branchWordForm 键 → 独立 branch 词形（与 worktree 叶词形同源——逐项独立修复纪律）。
func branchWordForm(key string) string {
	if leaf := worktreeLeafWordForm(key); leaf != "" {
		return "agent/" + leaf
	}
	return ""
}
