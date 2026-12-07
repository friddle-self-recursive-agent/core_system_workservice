// diffscope332.go —— 被审 diff 差异化检查面（issue #332 verify 提速第三招）：
// 被审变更文件集全为文档类（无 .go/.js/.ts 等代码文件）时，build 类检查词形整行跳过
// （Skipped 留痕可见，不冒充「审过」）——纯文档修复链 verify 不再吃 build 类检查的
// 编译/构建时长（文档链 verify 预期 ~2m→~30s）。
//
// 输入面：audit op 入参新可选词 changedFiles（被审变更文件相对路径集——装配层从
// DocumentDiff/planItem 读面挂接；缺席=差异化关断零翻转，全量检查照旧）。判定纯词形
// 后缀匹配，零外部调用。
package codeaudit

import (
	"path/filepath"
	"strings"
)

// codeFileExts 代码文件扩展词表（#332：.go/.js/.ts/.sh 等——含主流工程代码面；大小写
// 不敏感；.tsx/.jsx/.mjs/.cjs 等派生词形同算代码）。
var codeFileExts = map[string]bool{
	".go": true, ".js": true, ".mjs": true, ".cjs": true, ".jsx": true,
	".ts": true, ".tsx": true, ".sh": true, ".bash": true, ".py": true,
	".java": true, ".kt": true, ".rs": true, ".c": true, ".h": true,
	".cc": true, ".cpp": true, ".hpp": true, ".cs": true, ".rb": true,
	".php": true, ".swift": true, ".sql": true, ".proto": true,
}

// DocOnlyDiff 判定变更文件集是否纯文档（无任何代码扩展文件）。空集=false（判不出=
// 不差异化——保守照常全量检查，绝不借「判不出」跳检查）。
func DocOnlyDiff(files []string) bool {
	valid := false
	for _, f := range files {
		f = strings.TrimSpace(f)
		if f == "" {
			continue // 空白词形不是文件——不计入判定面
		}
		valid = true
		if codeFileExts[strings.ToLower(filepath.Ext(f))] {
			return false
		}
	}
	return valid // 空集/全空白=判不出=不差异化（保守照常全量检查）
}

// isBuildClassCheck 判定一条检查是否 build 类（#332 差异化跳过对象）：checker 引用或
// 规则词含 build 类词形（build/compile/vet/test/lint-build 家族——编译/构建/类型检查面；
// 纯文本 lint（personal-info/metadatainfo 等）不属此类，文档链照常跑）。
func isBuildClassCheck(checker, rule string) bool {
	for _, w := range []string{"build", "compile", "-vet", "vet-", "gotest", "typecheck", "tsc"} {
		if strings.Contains(strings.ToLower(checker), w) || strings.Contains(strings.ToLower(rule), w) {
			return true
		}
	}
	return false
}

// filterBuildChecksForDocOnly 纯文档 diff 的差异化剔除：build 类检查整行出列并列 Skipped
// （词形显式可见——「因纯文档 diff 跳过」≠「零发现」）。返回剔除后的待审集与跳过行集。
func filterBuildChecksForDocOnly(entries []checkEntry) ([]checkEntry, []Skipped) {
	kept := make([]checkEntry, 0, len(entries))
	skipped := []Skipped{}
	for _, e := range entries {
		if isBuildClassCheck(e.checker, e.rule) {
			skipped = append(skipped, Skipped{Rule: e.rule, Mode: modeCode,
				Reason: "纯文档 diff（无代码文件）——build 类检查差异化跳过（issue #332；补代码后恢复全量）"})
			continue
		}
		kept = append(kept, e)
	}
	return kept, skipped
}
