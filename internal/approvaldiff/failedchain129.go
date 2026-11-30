// failedchain129.go —— issue #129 batch-judge 输入增加 runs 投影（建议③）：
// 防重判据此前只看「是否有回评/在途记录」，不看子链终态与 commit/push 落地——失败的修复
// 链写了 Feedback 回评反而成为「已处理」证据（run379 实证：#108/#112/#114 失败链
// inner-timeout/service-timeout 零提交却被判 handled，此后每波 defer、零修复下发）。
//
// 本文件把子链终态从 runs 投影（#111 已有 Runs 注入面，零外呼）显式带进 judge briefing：
// status=failed 的子 run 按 involved/fanout 锚归到 issue，行词带失败分类
// （failed(inner-timeout) / failed(service-timeout) / failed）——失败链不进 handled 集合，
// 自动重新可下发；呈现层明示「不算已处理」，防失败链回评继续冒充 handled。
package approvaldiff

import (
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// failedChainRuns runs 投影失败链扫描（零外呼——#111 同款 ChildRunReader 读面）：
// status=failed 的 run 按两种锚归 issue —— ① run.Involved=Repository/...#<n>；
// ② DedupKey=fanout:<parent>:<n> 尾段。返回 key → 失败链行词列表（briefing 可读可追溯，
// 行词带失败分类：failed(inner-timeout)/failed(service-timeout)/failed）。
// runs 缺席（nil 或装配层 typed-nil）=空集（诚实降级，不冒充已查）。
func failedChainRuns(runs ChildRunReader) map[string][]string {
	out := map[string][]string{}
	if !runsReadable(runs) {
		return out
	}
	for _, c := range runs.State().Runs {
		if c.Status != workflow.RunFailed {
			continue // 只带失败终态——在途/终态收敛由 #40/#111 既有判据承接
		}
		k := issueOfInvolved(c.Involved)
		if k == "" && strings.HasPrefix(c.DedupKey, "fanout:") {
			if tail := c.DedupKey[strings.LastIndexByte(c.DedupKey, ':')+1:]; tail != "" {
				k = tail
			}
		}
		if k == "" {
			continue // 整仓父波（无 issue 锚）不入 issue 面
		}
		out[k] = append(out[k], fmt.Sprintf("run%d(%s)", c.Run, failedChainClass(c.History)))
	}
	return out
}

// failedChainClass 失败分类词形（History 边词——#127/#79 同源：inner-timeout=LLM 无回执、
// service-timeout=会话无回执；多行取最后一条失败行——重派终态权威）。无标记行=failed。
func failedChainClass(hist []workflow.HistoryRow) string {
	cls := "failed"
	for _, h := range hist {
		switch h.On {
		case workflow.EdgeInnerTimeout:
			cls = "failed(inner-timeout)"
		case workflow.EdgeServiceTimeout:
			cls = "failed(service-timeout)"
		}
	}
	return cls
}

// mergeFailedChains 失败链并入处理状态（handlingStatuses 消费）：REST 回评未判 handled
// 的 issue，runs 投影有失败终态即带 FailedChain 标记（不算 handled——失败链自动重新可
// 下发）；已 handled（带 SHA 落地回评）不翻转——落地证据优先。
func mergeFailedChains(states map[string]*issueHandlingState, failed map[string][]string) {
	for k, runs := range failed {
		st, ok := states[k]
		if !ok {
			continue // 批外 issue 不引入（briefing 只注批内行）
		}
		if st.Handled {
			continue // 带 SHA 落地的 handled 不被失败行翻转
		}
		st.FailedChain = true
		st.FailedRuns = runs
	}
}
