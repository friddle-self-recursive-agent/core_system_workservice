// singlegate461.go —— issue 波次串行门（#461，2026-12-10 用户裁定原话：「等这一波
// issue 全关闭了才到下一个 issue」）：
//
//	判定层硬闸（先于 #111 在途滤重）：
//	  ① 全局有在途 fix 子链（fanout:* 非终态）→ 本批所有 fix 项 defer（单波门：
//	     上一波在途——串行纪律）；
//	  ② 无在途链 → 本批只放行**第一个** fix 项，其余 fix 项 defer（波内并发=
//	     runtime.ghIssueWatch.waveConcurrency，缺省 1=逐条串行）。
//	defer 理由固化「单波门」词形（plan 文档与审批 judge 可见可追溯）。defer 项不丢：
//	链终态后下一拍 judge 重判自然续上（既有重判语义）。
//
// 取值：Scheme.GhIssueWatchWaveConcurrency（scheme 直配单通路，R-ENG-24）；<=0=1。
package approvaldiff

import (
	"strings"
)

// singleWaveGate 判定（#461）：返回被收敛为 defer 的项数。
// allInFlight=全局存在在途 fix 子链（真值时整个批次 fix 全 defer）；allowed=波内并发额度。
func singleWaveGate(items []planItem, allInFlight bool, allowed int) int {
	if allowed < 1 {
		allowed = 1
	}
	n := 0
	if allInFlight {
		for i := range items {
			if items[i].Action == "fix" {
				items[i].Action = "defer"
				items[i].Reason = "单波门：上一波修复子链仍在途——串行纪律（全关闭才开下一波，#461）"
				n++
			}
		}
		return n
	}
	for i := range items {
		if items[i].Action != "fix" {
			continue
		}
		if allowed > 0 {
			allowed--
			continue
		}
		items[i].Action = "defer"
		items[i].Reason = "单波门：波内并发额度已用满（waveConcurrency）——本项排队，链终态后下一拍重判（#461）"
		n++
	}
	return n
}

// anyInFlightFixChain 全局是否存在在途 fix 子链（fanout:* 非终态——修复波在途的唯一判据）。
func anyInFlightFixChain(runs ChildRunReader) bool {
	if !runsReadable(runs) {
		return false
	}
	for _, c := range runsBoundedOrEmpty(runs).Runs {
		if !inFlightStatus(c.Status) {
			continue
		}
		if strings.HasPrefix(c.DedupKey, "fanout:") || c.ParentRun > 0 {
			return true
		}
	}
	return false
}

// guardSingleWave461 装配面入口：allowed=scheme 直配波内并发（Runner.WaveConcurrency，
// 装配期 scheme.GhIssueWatchWaveConcurrency 注入一次）→ 扫在途链 → 机械收敛。
func guardSingleWave461(items []planItem, runs ChildRunReader, allowed int) int {
	return singleWaveGate(items, anyInFlightFixChain(runs), allowed)
}
