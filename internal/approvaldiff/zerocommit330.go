// zerocommit330.go —— 计划期「已收敛稿未落码」去重（issue #330 判据③补半边）。
//
// #111 在途滤重只认非终态 run——而实际（2026-12-07 14 条 fix 链）里子流程 4–11 分钟即以
// converged 收敛（零 commit 占位稿），下一轮 timer/事件批再来时该 issue 已不在途集合，
// judge 判 fix → 重起一条链 → 又 30s 空收敛 → 循环（#319×3/#301×3/#318×4/#324×2 实证）。
// dedup40 handled 判据要求回帖带 commit=sha——零 commit 链回帖不算 handled，堵不住这条缝。
//
// 本节把在途判据扩到「窗口内 converged 但零 commit 的 issue 锚 run」（已收敛稿未落码）：
// 计划期命中 → judge 判 fix 机械收敛为 defer，理由固化 [zero-commit-gap] 依据。重入纪律：
// 前链 failed（含 #330 判据②的 zero-commit-gap 终态）或超窗口自然放行——失败链让位重发
// （#129 既有口径），窗口只压同轮/连轮重放，不锁死 issue。
package approvaldiff

import (
	"fmt"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// zeroCommitReentryWindow 已收敛稿未落码的重入压制窗（起点=run.StartedAt）：窗内 converged
// 零 commit 的 issue 链算「未落码在途」，窗外/failed/超时放行重入。
const zeroCommitReentryWindow = 30 * time.Minute

// zeroCommitReentryAnchors 窗口内「converged ∧ 零关联 commit ∧ involved 锚到 issue」的
// run 全集（runs 投影即时查询，零外呼）——返回 key(issue 号) → 锚词列表。runs 缺席=空集
// 无 StartedAt（恢复/桩行）不判（#227「不可考不判」同口径）。
func zeroCommitReentryAnchors(runs ChildRunReader, now time.Time) map[string][]string {
	out := map[string][]string{}
	if !runsReadable(runs) {
		return out
	}
	for _, c := range runsBoundedOrEmpty(runs).Runs {
		if c.Status != schemelib.RunStatusConverged || len(c.Relations.Commits) > 0 {
			continue
		}
		if c.StartedAt.IsZero() || now.Sub(c.StartedAt) > zeroCommitReentryWindow || now.Sub(c.StartedAt) < 0 {
			continue
		}
		if k := issueOfInvolved(c.Involved); k != "" {
			anchor := fmt.Sprintf("run%d(zero-commit-gap)", c.Run)
			if !containsString(out[k], anchor) {
				out[k] = append(out[k], anchor)
			}
		}
	}
	return out
}

// zeroCommitReentryReason defer(已收敛稿未落码) 判定形态（计划项 reason 固化——审批 judge
// 与 issue 回帖可见）。
func zeroCommitReentryReason(key string, anchors []string) string {
	return fmt.Sprintf("judge 已收敛稿未落码滤重：issue #%s 近期修复链已 converged 但零 commit（%s）"+
		"——[zero-commit-gap] 不重复下发，重入需前链 failed/超时或超窗（issue #330 判据③）",
		key, strings.Join(anchors, ", "))
}

// guardZeroCommitReentry 判定层机械收敛：judge 仍把「已收敛稿未落码」的 issue 判 fix 时
// 强制改 defer（不依赖 LLM 自觉）。不改 defer/open 项；返回改写数。
func guardZeroCommitReentry(items []planItem, anchors map[string][]string) int {
	n := 0
	for i := range items {
		if items[i].Action != "fix" {
			continue
		}
		a := anchors[items[i].Key]
		if len(a) == 0 {
			continue
		}
		items[i].Action = "defer"
		items[i].Reason = zeroCommitReentryReason(items[i].Key, a) + mergeReason(items[i].Reason)
		n++
	}
	return n
}
