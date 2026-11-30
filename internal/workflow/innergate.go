// innergate.go —— issue #127 inner-agent 派发容量闸（复用 fanout 并发旋钮，跨父 run 共享）。
//
// 根因（#127）：#103 的 FanoutGate 只闸住 dispatchFanout 的 StartChildRun（建子 run 很快），
// 子链随后各自在锁外派发 RunInner 直调 LLM——9 条 fanout 子链同拍打满出口，无回执被 15min
// 统一闸判死。本闸把 fanout 并发旋钮复用为 inner LLM 派发的进程级上限：超额在 goroutine
// 内排队（不阻塞 Advance 主环），建闸上限<=0=无界直通零翻转。
package workflow

import "sync"

// innerDispatch 全局 inner 派发闸（进程级一道——LLM 出口是共享资源，不能按父 run 分闸）。
// 生效配置变更后惰性换闸：在途 goroutine 仍持旧闸引用，Release 归旧闸，不污染新闸计数。
var innerDispatch struct {
	mu    sync.Mutex
	limit int
	gate  *FanoutGate
}

// InnerDispatchGate 当前 inner-agent LLM 派发闸（FanoutGate 同款 Acquire/Release 语义，
// nil-safe 无界零翻转）。上限取 CurrentIssueScan().FanoutMaxConcurrent（--fanout-concurrency
// ——0=既有无界语义，1..64=同拍最多 N 条 RunInner 在飞，超出排队）。
func InnerDispatchGate() *FanoutGate {
	limit := CurrentIssueScan().FanoutMaxConcurrent
	innerDispatch.mu.Lock()
	defer innerDispatch.mu.Unlock()
	if innerDispatch.gate == nil || innerDispatch.limit != limit {
		innerDispatch.limit = limit
		innerDispatch.gate = NewFanoutGate(limit)
	}
	return innerDispatch.gate
}
