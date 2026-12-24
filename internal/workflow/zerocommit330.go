// zerocommit330.go —— 收敛零 commit 闸（issue #330 判据②：verify 验收判据补 commit 佐证）。
//
// 实际（2026-12-07 14 条 fix 链实证）：bug 类修复子流程全相位走完即 converged，main 零循环
// commit——Executing 30s 空翻 Verifying（真写码没发生），converged 词面谎称完成。#281 已把
// 发版判据收紧到「子流程必须有真实 commit」（approvaldiff chainsWithCommits），但子流程自身的
// converged 判据仍是纯相位序列尾——零 commit 的子流程照样以 converged 进父 join 汇总。
//
// 本闸在引擎侧收敛点（F-04 正向末步收束）补确定性判据：bug 类修复子流程（①子流程 ParentRun>0；
// ②involved 锚到 issue（Repository/...#<纯数字>）；③声明了 developer-system develop 节点）
// 收束时 Relations.Commits 为空 → 不落 converged，显式 failed + [zero-commit-gap] 轨迹行。
// 缺口形态随子流程终态上行父 join（merge-results 子流程汇总/issue 回帖可见）。
//
// 与 #222 delivery-gap 闸同范式（同收敛点同闸形，先 delivery 后 zero-commit）；与 #281 发版
// 判据互补：#281 拦「零 commit 谎称发版证据」，本闸拦「零 commit 谎称子流程完成」。
// 边界：父 run（批次/汇总链）零作用——发版证据在子流程（#281 口径）；involved 无 issue 锚
// （部署/巡检链）与无 developer 节点的链零翻转——doc/文档链照旧由 #281 兜底不误杀。
package workflow

import (
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// developerSystemService 引擎侧 developer 服务判族（与 cmd/cored isDeveloperService 同账：
// I examples 的 developer-system 与 D builtin 的 builtin-developer-system——workflow 包不能
// 反向 import cmd，形态在此单点声明）。
func developerSystemService(service string) bool {
	switch strings.TrimSpace(service) {
	case "developer-system", "builtin-developer-system":
		return true
	}
	return false
}

// involvedIssueAnchor involved 锚是否指向 issue（末段 #<纯数字>，#219 口径同源）：
// bug 类修复链的 involved 恒带 issue 号——无 # 或末段非纯数字（整仓/Workflow 锚）=非 bug 链。
func involvedIssueAnchor(involved string) string {
	i := strings.LastIndexByte(involved, '#')
	if i < 0 || i == len(involved)-1 {
		return ""
	}
	n := involved[i+1:]
	for _, ch := range n {
		if ch < '0' || ch > '9' {
			return ""
		}
	}
	return n
}

// hasDeveloperDevelopNode run 是否声明 developer-system 的 develop 节点（bug 修复链执行面
// 特征——doc/verify/deploy-only 链零作用）。
func hasDeveloperDevelopNode(run *RunRecord) bool {
	for _, n := range run.Nodes {
		if n.Unit == schemelib.NodeUnitService && n.Op == "develop" && developerSystemService(n.Service) {
			return true
		}
	}
	return false
}

// zeroCommitGapLocked 收敛零 commit 闸判定（调用方持 r.mu；纯投影查——commit 证据读
// run.Relations.Commits，service 桥会话完成时已提取挂入）。命中=bug 类修复子流程收束时
// 零关联 commit（占位稿/空收敛），不得谎称 converged。
func zeroCommitGapLocked(run *RunRecord) (bool, string) {
	if run == nil || run.ParentRun == 0 {
		return false, "" // 只作用修复子流程——父 run 发版证据判据在 #281（merge-results）
	}
	issue := involvedIssueAnchor(run.Involved)
	if issue == "" {
		return false, "" // 非 bug 类（无 issue 锚）零翻转——部署/巡检/文档链不误杀
	}
	if !hasDeveloperDevelopNode(run) {
		return false, "" // 无 developer 执行面的链零翻转
	}
	if len(run.Relations.Commits) > 0 {
		return false, "" // commit 佐证在册——正常收束
	}
	return true, fmt.Sprintf("[zero-commit-gap] bug 类修复子流程（issue #%s）收束时无关联 commit "+
		"（Relations.Commits 空=developer 会话未产出 diff/commit 证据）——，"+
		"显式 failed 待重修（issue #330 判据②：修复链绿必须 commit 佐证；#281 发版判据同口径）", issue)
}
