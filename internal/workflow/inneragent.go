// inneragent.go —— 内置轻量 agent 执行单元（2026-11-28 用户裁定「doc-apply 的审批以及部分
// 服务运行起来可以使用内置的 agent 来做润滑剂。即低智商要求的可以使用内置 agent」）。
//
// 形态：节点 phases 行 executor: inner（unit=agent|service）——引擎内直调 Provider 轻量
// LLM（ops_core_inner_agent 形态，不拉 session 零启动开销）：挂起（suspendWhy=inner-agent）
// →锁外派发 RunInner（实现=装配层 approvaldiff.Runner：op 语义+产物入库）→完成调 InnerDone
// 续行（on=inner-resume 轨迹行，SessionID 空=轻量通路无会话锚）。重型通路（executor 缺省/
// dsh）=既有行为面零翻转。
package workflow

import (
	"fmt"
	"os"
	"time"
	"unicode/utf8"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// EdgeInnerSpawn / EdgeInnerResume 轨迹行形态（新载荷键=代际判别器）。
const (
	EdgeInnerSpawn  = "inner-spawn"
	EdgeInnerResume = "inner-resume"
	// EdgeInnerRetry #127 inner 无回执超时后指数退避重派轨迹行（重派留痕即计数锚）。
	EdgeInnerRetry = "inner-retry"
	// EdgeInnerTimeout #127 重派后仍无回执的失败终态轨迹行（合并报告分类取证锚）。
	EdgeInnerTimeout = "inner-timeout"
	// EdgeInnerFail batch-judge-regression：实现侧 RunInner 显式失败回执轨迹行——失败
	// 不再静默吞掉（原形态 err→return 零痕迹，run 只能等 15min 闸盲等；prod run
	// 30341/30362/30424/30455 实证：judge 失败原因在 run 面零可见）。run 仍保持挂起
	// （终态收敛仍归 inner-retry/inner-timeout 闸），本行只补「失败已发生+原因」的可见面。
	EdgeInnerFail = "inner-fail"
)

// SuspendInner 挂起原因词（RunRecord.SuspendWhy——内置轻量 agent 执行窗口）。
const SuspendInner = "inner-agent"

// innerSuspendTimeout inner 挂起超时阈值（Advance 超时闸——宽于 LLM 重试族合法耗时；
// 2026-11-28 run176 实际：无闸=网关黑洞时 run 永久挂死 join 永不满足）。
const innerSuspendTimeout = 15 * time.Minute

// #127 无回执重派参数：超阈值先指数退避重派一次（留痕 inner-retry 行、重新计时），
// 再挂才落失败终态。退避 base*2^attempt 与 retry42.OnFailedView.BackoffFor 同形态。
const (
	innerMaxRetries       = 1
	innerRetryBackoffBase = 2 * time.Second
	innerRetryBackoffMax  = 2 * time.Minute
)

// innerSuspendedTooLong inner 挂起时长判定（History 末个 inner 起跑行起算——纯查投影；
// 无起跑行=不判超时防御）。#127：inner-retry 同为起跑锚（重派后重新计时，不被旧 spawn
// 锚立刻误杀）。行 At=RFC3339Nano。
func innerSuspendedTooLong(hist []HistoryRow, limit time.Duration) bool {
	for i := len(hist) - 1; i >= 0; i-- {
		if hist[i].On != EdgeInnerSpawn && hist[i].On != EdgeInnerRetry {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, hist[i].At)
		if err != nil {
			return false
		}
		return time.Since(at) > limit
	}
	return false
}

// innerRetryCount 已重派次数（History 内 inner-retry 行数——重派留痕即计数，重启回放同源）。
func innerRetryCount(hist []HistoryRow) int {
	n := 0
	for _, h := range hist {
		if h.On == EdgeInnerRetry {
			n++
		}
	}
	return n
}

// InnerRequestID inner 派发幂等键（#294-5 item5）：同 run 同节点的首派与重派=**同键**
// （重派带同 requestId——实现侧按键去重迟到回执/在途重入，不再重复执行双计费）。键含 run
// 序号与节点名（run 内节点粒度；跨 run 不互撞）。导出=引擎与实现侧（approvaldiff）共用
// 同一公式，键形态零双源漂移。
func InnerRequestID(run RunRecord, node NodeView) string {
	return fmt.Sprintf("inner:%d:%s", run.Run, node.Name)
}

// lastInnerDispatchKey 末条 inner 起跑行（spawn/retry）携带的幂等键（Evidence 形态；
// 无起跑行或行未带键=空串——旧代 run 无键，回执匹配退回既有形态）。
func lastInnerDispatchKey(hist []HistoryRow) string {
	for i := len(hist) - 1; i >= 0; i-- {
		if hist[i].On == EdgeInnerSpawn || hist[i].On == EdgeInnerRetry {
			return hist[i].Evidence
		}
	}
	return ""
}

// innerRetryKey 超时重派的新生代幂等键（#298——#294-5 回归修复）：base 键加 `#r<gen>`
// 世代后缀。语义=超时重派是**新一次执行请求**（新 requestId）：实现侧「同键在途共享」
// 只允许合并同 requestId 的并发在途调用，不得把超时重派合并进已死的首派执行（首派无
// 回执黑洞时重派被共享吞=闸永远无人执行——run 27222 实证）。世代后缀同时使原会话迟到
// 回执（旧代键）被 InnerDoneKeyed 键比对自然丢弃，不接管重派后的执行窗口。gen 从 1 起
// （首派=无后缀 base 键；第 n 次重派=#r n）。
func innerRetryKey(base string, gen int) string {
	return fmt.Sprintf("%s#r%d", base, gen)
}

// InnerRequestKeyed inner 派发幂等键面（#294-5 item5——可选能力）：引擎每次派发（含重派）
// 前把稳定幂等键（InnerRequestID 同式）交给实现侧；实现侧按键做在途/迟到回执去重（同键
// 第二次派发=等待/复用首个执行的结果，不再重复 LLM 调用重复执行双计费）。实现须轻量非阻塞。
type InnerRequestKeyed interface {
	SetInnerRequestKey(run RunRecord, node NodeView, key string)
}

// InnerFailureReporter inner 执行失败回执面（batch-judge-regression——可选能力）：实现侧
// RunInner 返回 err≠nil 时引擎锁外回执，run 面落 inner-fail 轨迹行（原因可见），不再静默。
// 实现须轻量非阻塞；未实现=零翻转（既有静默形态不变）。
type InnerFailureReporter interface {
	InnerFailKeyed(runID int64, key, node, errMsg string) bool
}

// innerRetryBackoff 第 attempt 次无回执后的退避时长（attempt 从 0 起：base*2^attempt，
// 封顶 innerRetryBackoffMax 防无界等待；非法 attempt=基准值）。
func innerRetryBackoff(attempt int) time.Duration {
	return innerBackoffFor(innerRetryBackoffBase, attempt)
}

// innerRetryBackoffFor 生效退避（RunOptions.InnerRetryBackoff 显式正值=覆盖基准，
// <=0=走缺省 2s；指数与封顶口径同 innerRetryBackoff——测试/部署可收紧等待）。
func (r *RunLog) innerRetryBackoffFor(attempt int) time.Duration {
	if r != nil && r.opts.InnerRetryBackoff > 0 {
		return innerBackoffFor(r.opts.InnerRetryBackoff, attempt)
	}
	return innerRetryBackoff(attempt)
}

func innerBackoffFor(base time.Duration, attempt int) time.Duration {
	if base <= 0 {
		return 0
	}
	if attempt < 0 {
		attempt = 0
	}
	if attempt > 16 {
		attempt = 16
	}
	d := base
	for i := 0; i < attempt; i++ {
		if d >= innerRetryBackoffMax {
			return innerRetryBackoffMax
		}
		d *= 2
	}
	if d > innerRetryBackoffMax {
		return innerRetryBackoffMax
	}
	return d
}

// innerNoReply 子 run 是否 inner LLM 无回执失败（History 含 inner-timeout 行——
// 合并报告把「inner 无回执」与「代码修复失败」分开计数的取证锚；纯查无 IO）。
func innerNoReply(hist []HistoryRow) bool {
	for _, h := range hist {
		if h.On == EdgeInnerTimeout {
			return true
		}
	}
	return false
}

// innerGateLocked 停留门：当前相位=executor=inner 的 agent/service 节点且未执行过
// （History 无 inner-spawn 行）→挂起（suspendWhy=inner-agent）+派发请求。执行完成
// InnerDone 翻 running，下轮本门放行（History 标记防重复）沿表 advance 离开。
// 调用方持 r.mu；InnerAgent 缺席=零翻转（返回 nil 既有行为面不变）。
func (r *RunLog) innerGateLocked(run *RunRecord) *spawnReq {
	if r.opts.InnerAgent == nil {
		trace("gate-skip nil-inner-agent run=" + fmt.Sprint(run.Run))
		return nil
	}
	node, ok := nodeOfPhase(run.Nodes, run.Phase)
	if !ok {
		trace("gate-skip no-node run=" + fmt.Sprint(run.Run) + " phase=" + run.Phase + " nodes=" + fmt.Sprint(len(run.Nodes)))
		return nil
	}
	if node.Executor != "inner" {
		trace("gate-skip exec=" + node.Executor + " unit=" + string(node.Unit) + " phase=" + run.Phase)
		return nil
	}
	if node.Unit != schemelib.NodeUnitAgent && node.Unit != schemelib.NodeUnitService {
		trace("gate-skip unit=" + string(node.Unit))
		return nil
	}
	for _, h := range run.History {
		if h.On == EdgeInnerSpawn && h.To == run.Phase {
			return nil // 已执行过（InnerDone 续行回本相位）——放行 advance 离开
		}
	}
	at := stampNano(time.Now())
	run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeInnerSpawn, At: at,
		Evidence: InnerRequestID(*run, node)}) // #294-5：派发幂等键随起跑行留痕（回执匹配锚）
	run.Status = RunSuspended
	run.SuspendWhy = SuspendInner
	if r.opts.Store != nil {
		persistAppend("run 内置 agent 挂起", r.opts.Store.AppendRun(runToRow(*run)))
	}
	return &spawnReq{kind: spawnKindInner, run: *run, node: node}
}

// nodeOfPhase 相位 → 节点投影（landInnerLocked 辅助——纯查投影）。
func nodeOfPhase(nodes []NodeView, phase string) (NodeView, bool) {
	for _, n := range nodes {
		if n.Phase == phase {
			return n, true
		}
	}
	return NodeView{}, false
}

// innerNodeOf 相位 → executor=inner 的执行单元节点（纯查投影；innerGateLocked 的查表半边
// 独立形——StartRun 受理首步钩子复用同一判定口径，落点判定零双源漂移）。
func innerNodeOf(nodes []NodeView, phase string) (NodeView, bool) {
	for _, n := range nodes {
		if n.Phase == phase && n.Executor == "inner" && (n.Unit == schemelib.NodeUnitAgent || n.Unit == schemelib.NodeUnitService) {
			return n, true
		}
	}
	return NodeView{}, false
}

// InnerDone 内置轻量 agent 完成信号的 run 域续行（匹配口径=ServiceSignal 同款但只作用于
// SuspendWhy=inner-agent 的当前 run；TargetRun>0=定向覆盖）。命中=沿轨迹落续行行
// （on=inner-resume）、status 翻回 running（SuspendWhy 清空），下轮 Advance 沿表续行。
// decision 判断词（2026-11-28 分叉裁决——inner 产出 JSON decision 字段/[decision:词] 标记，
// 语义同 OpsSignal：命中判断边立即走+落点钩子派发；未命中/未携带=机械 advance 兜底）。
func (r *RunLog) InnerDone(runID int64, note, decision string) {
	r.InnerDoneKeyed(runID, "", note, decision) // 无键=既有形态（旧实现回执不做键匹配——零翻转）
}

// InnerDoneKeyed 内置轻量 agent 完成回执（#294-5 item5 幂等形）：key=派发幂等键
// （InnerRequestID 同式，实现侧经 InnerRequestKeyed/回执透传）。key 空=既有形态零翻转；
// key 非空=与 run 当前末条 inner 起跑行的键比对——**键不符=迟到/跨代回执，幂等 noop**
// （原会话迟到不再接管重派后的执行窗口，重复执行双计费的回执侧收口）。返回 false=零作用。
func (r *RunLog) InnerDoneKeyed(runID int64, key, note, decision string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.ring) - 1; i >= 0; i-- {
		run := &r.ring[i]
		if run.Run != runID {
			continue
		}
		if run.Status != RunSuspended || run.SuspendWhy != SuspendInner {
			return false // 非内置 agent 挂起态（已续行/被别的窗口接管）=幂等 noop
		}
		if key != "" {
			if cur := lastInnerDispatchKey(run.History); cur != "" && cur != key {
				trace("inner-done 键不符（迟到回执丢弃） run=" + fmt.Sprint(runID) + " got=" + key + " want=" + cur)
				return false // 迟到/跨代回执——不接管（#294-5）
			}
		}
		at := stampNano(time.Now())
		run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeInnerResume, At: at, SessionID: note, Note: truncateRunNote(note2Summary(decision))})
		run.Status = RunRunning
		run.SuspendWhy = ""
		// 判断分叉（同 OpsSignal/ServiceSignal——judge 产出词驱动分叉边；命中即走+落点派发）。
		if d := decision; d != "" {
			if next, ok := stepByTable(run.Transitions, run.Phase, d); ok && next != run.Phase {
				run.History = append(run.History, HistoryRow{From: run.Phase, To: next, On: d, At: stampNano(time.Now())})
				run.Phase = next
				if sp := r.landAfterAdvanceLocked(run, next); sp != nil {
					r.dispatchSpawnReq(*sp) // InnerDone 调用方=派发 goroutine（非锁路径）——同步派发安全
				}
			}
		}
		if r.opts.Store != nil {
			persistAppend("run 内置 agent 续行", r.opts.Store.AppendRun(runToRow(*run)))
		}
		return true
	}
	return false
}

// truncateRunNote 注记截断（history Note 词面上限——同 opsNoteMax 口径的引擎侧形）。
// #544：字节截断会切在多字节字符中间产出非法 UTF-8（同 run 2117 merge clip 同族病——
// 注记随 run 投影进快照/merge children，下游 yaml 解析拒收）。改按 rune 边界截断。
func truncateRunNote(s string) string {
	const noteMax = 220
	if len(s) <= noteMax {
		return s
	}
	end := 0
	size := 0
	for i, c := range s {
		w := utf8.RuneLen(c)
		if w < 0 {
			w = 3
		}
		if size+w > noteMax {
			break
		}
		size += w
		end = i + len(string(c))
	}
	return s[:end] + "…"
}

// InnerFailKeyed 内置轻量 agent 失败回执（batch-judge-regression——InnerFailureReporter
// 实现）：RunInner err≠nil 时引擎锁外回执，run 面落 inner-fail 轨迹行（原因可见），
// run 仍保持挂起（终态收敛归 inner-retry/inner-timeout 闸既有语义）。key=派发幂等键
// （与 InnerDoneKeyed 同口径——键不符=迟到/跨代回执，幂等 noop）。返回 false=零作用。
// 原形态（err→静默 return，run 面零痕迹等 15min 闸）是 batch-judge「秒败无痕」的
// 直因之一——prod run 30341/30362/30424/30455 的 judge 失败原因只落在 stderr trace
// （部署面 redirect /dev/null 后完全不可见）。
func (r *RunLog) InnerFailKeyed(runID int64, key, node, errMsg string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.ring) - 1; i >= 0; i-- {
		run := &r.ring[i]
		if run.Run != runID {
			continue
		}
		if run.Status != RunSuspended || run.SuspendWhy != SuspendInner {
			return false // 非内置 agent 挂起态（已续行/已终态/被别的窗口接管）=幂等 noop
		}
		if key != "" {
			if cur := lastInnerDispatchKey(run.History); cur != "" && cur != key {
				return false // 迟到/跨代失败回执——不落痕（#294-5 同口径）
			}
		}
		run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeInnerFail,
			At: stampNano(time.Now()), Evidence: key,
			Note: truncateRunNote("inner 执行失败（节点=" + node + "）：" + errMsg)})
		if r.opts.Store != nil {
			persistAppend("run 内置 agent 失败留痕", r.opts.Store.AppendRun(runToRow(*run)))
		}
		return true
	}
	return false
}

// note2Summary 判断词的注记摘要（decision 携带的轨迹可读形——「decision:<词>」；空=空串）。
func note2Summary(decision string) string {
	if decision == "" {
		return ""
	}
	return "decision:" + decision
}

// trace 部署探针（stderr 黑洞——文件尾随取证；R-ENG-8 tmp 口径）。
func trace(msg string) {
	if f, err := os.OpenFile("/tmp/approvaldiff.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
		fmt.Fprintf(f, "%s %s\n", time.Now().Format("15:04:05"), msg)
		f.Close()
	}
}
