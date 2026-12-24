// retry42_advance.go —— #39/#42 + H2/H3 的推进侧消费面（advance.go 两阶段推进的窄接入）：
//   - verify 失败：onFail=retry-develop 走既有判断边回 Executing（loopCount/maxRetryLoops/
//     briefing），耗尽转 onFailed 退避 → 升级；
//   - onFailed：backoff（RetryAfter 门，到期下轮重审）/maxAttempts/EscalateTo 机械消费；
//   - onEscalate：pause（立即 Paused）/finish-tick（下轮入口停）/continue（仅通知）三策略；
//   - rollback 四类：never/auto[code|agent|human]/ask/optional+irreversible 走既有通路。
//
// 所有新行为均以 run 上投影的声明为闸：零声明（builtin/旧对象）=既有行为面零翻转；
// 升级/回滚派发在锁外（与 Verify blocked 上报同款非阻塞契约）。
package workflow

import (
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// escalateNote 升级上报载荷（锁内收集、advance 出锁后逐条回调 OnEscalate）。
type escalateNote struct {
	run    RunRecord
	reason string
	target string
	notify string
}

// pauseForEscalateLocked 立即暂停：相位切侧轨 Paused、挂起形态=escalate，原相位存 PausedFrom
// 供 Resume 还原（调用方持 r.mu；返回上报载荷）。
func (r *RunLog) pauseForEscalateLocked(run *RunRecord, reason string) *escalateNote {
	from := run.Phase
	if run.Retry.PausedFrom != "" {
		from = run.Retry.PausedFrom
	}
	note := &escalateNote{run: *run, reason: reason,
		target: run.OnFailed.EscalateTarget(), notify: run.OnEscalate.Notify}
	run.Retry.PausedFrom = from
	run.Retry.EscalatePending = ""
	run.Phase = string(Paused)
	run.Status = RunSuspended
	run.SuspendWhy = SuspendEscalate
	histAppend(run, from, string(Paused), "escalate-pause")
	if len(run.History) > 0 {
		run.History[len(run.History)-1].Note = reason
	}
	// #353 节点终态判定结论入稿：escalate-pause 判定结论（升级原因）随 run 可复盘。
	landNodeVerdict(run, run.PhaseNodeOf(from), "escalate-pause", reason)
	note.run = *run
	return note
}

// applyEscalateLocked H3 三策略落点（调用方持 r.mu）：
//   - pause=立即 Paused 挂起；
//   - finish-tick=记 EscalatePending，下一轮 Advance 入口才暂停（本轮跑完再停）；
//   - continue=只留轨迹行+上报，不停。
func (r *RunLog) applyEscalateLocked(run *RunRecord, reason string) *escalateNote {
	note := &escalateNote{run: *run, reason: reason,
		target: run.OnFailed.EscalateTarget(), notify: run.OnEscalate.Notify}
	switch run.OnEscalate.EscalateAction() {
	case "continue":
		histAppend(run, run.Phase, run.Phase, "escalate-continue")
		if len(run.History) > 0 {
			run.History[len(run.History)-1].Note = reason
		}
		// #353 节点终态判定结论入稿：escalate-continue（只上报不停）判定结论随 run 可复盘。
		landNodeVerdict(run, run.PhaseNodeOf(run.Phase), "escalate-continue", reason)
	case "finish-tick":
		run.Retry.EscalatePending = reason
		histAppend(run, run.Phase, run.Phase, "escalate-pending")
		if len(run.History) > 0 {
			run.History[len(run.History)-1].Note = reason
		}
		// #353 节点终态判定结论入稿：escalate-pending（本轮跑完即停）判定结论随 run 可复盘。
		landNodeVerdict(run, run.PhaseNodeOf(run.Phase), "escalate-pending", reason)
	default: // pause（缺省）
		return r.pauseForEscalateLocked(run, reason)
	}
	note.run = *run
	return note
}

// EscalateResume H3 恢复入口（人批 Resume=Apply）：命中 Paused+escalate 挂起的 run →
// 还原 PausedFrom 相位、翻回 running、清 EscalatePending/PausedFrom，留 escalate-resume
// 轨迹并写穿透。未命中/非 escalate 挂起=零动作 false（幂等防御）。
func (r *RunLog) EscalateResume(runID int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.escalateResumeLocked(runID)
}

// escalateResumeLocked EscalateResume 的无锁内核（调用方持 r.mu——ResumeSignal 定向批准
// 扫描环时在锁内调直接用本函数；外部锁包装入口走 EscalateResume。2026-12-06 死锁实证：
// 持锁路径调 EscalateResume 再取 r.mu=全局冻结，runs 投影/advance 全停，run 26674 批）。
func (r *RunLog) escalateResumeLocked(runID int64) bool {
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		return false
	}
	run := &r.ring[idx]
	if run.Status != RunSuspended || run.SuspendWhy != SuspendEscalate || Phase(run.Phase) != Paused || run.Retry.PausedFrom == "" {
		return false
	}
	to := run.Retry.PausedFrom
	histAppend(run, run.Phase, to, "escalate-resume")
	run.Phase, run.Status, run.SuspendWhy = to, RunRunning, ""
	run.Retry.PausedFrom = ""
	run.Retry.EscalatePending = ""
	if r.opts.Store != nil {
		persistAppend("run 升级恢复", r.opts.Store.AppendRun(runToRow(*run)))
	}
	return true
}

// consumePendingEscalate finish-tick 下一轮入口收口（调用方持 r.mu）：running run 携带
// EscalatePending → 立即暂停（本轮已在上轮跑完）。返回非 nil=本轮该 run 零迁移。
func (r *RunLog) consumePendingEscalate(run *RunRecord) *escalateNote {
	if run.Status != RunRunning || run.Retry.EscalatePending == "" {
		return nil
	}
	return r.pauseForEscalateLocked(run, run.Retry.EscalatePending)
}

// rollbackForLocked #42 四类回滚分派（调用方持 r.mu）：节点级 rollback 优先、workflow 级
// 次之、onFailed.rollbackPolicy 兜底；解析为既有通路（connectops/inner/人审升级/直修），
// 留 rollback-<path> 轨迹（含 description/docRef/原因——人/Agent 诊断可回查）。
// 返回派发请求（ops/inner 通路；ask/human/none 通路=nil，由 onEscalate 的通知/暂停承载）。
func (r *RunLog) rollbackForLocked(run *RunRecord, reason string) *spawnReq {
	rb := run.Rollback
	if node, ok := nodeOfPhase(run.Nodes, run.Phase); ok && node.Rollback.Policy != "" {
		rb = node.Rollback // 节点级细则优先（by-step 语义：逐节点声明）
	}
	if rb.Policy == "" || rb.Policy == RollbackByStep {
		if p := strings.TrimSpace(run.OnFailed.RollbackPolicy); p != "" && p != RollbackByStep {
			rb.Policy = p
		}
	}
	path := rb.ResolvePath()
	detail := strings.TrimSpace(rb.Description)
	if rb.DocRef != "" {
		if detail != "" {
			detail += "；"
		}
		detail += "docRef=" + rb.DocRef
	}
	histAppend(run, run.Phase, run.Phase, "rollback-"+string(path))
	last := len(run.History) - 1
	if last >= 0 {
		run.History[last].Note = "回滚分派 " + string(path) + "（" + reason + "）" + detail
	}
	// #353 节点终态判定结论入稿：rollback-<path> 判定结论（原因+detail）随 run 可复盘。
	landNodeVerdict(run, run.PhaseNodeOf(run.Phase), "rollback-"+string(path), "回滚分派 "+string(path)+"（"+reason+"）"+detail)
	params := map[string]any{"description": rb.Description, "docRef": rb.DocRef, "reason": reason}
	switch path {
	case RollbackPathOps: // auto+code：既有 connectops 通路派发逆 op
		op := rb.InverseOp
		if op == "" {
			op = "rollback"
		}
		connector := rb.DocRef // docRef 非执行锚，connector 取失败节点声明
		if node, ok := nodeOfPhase(run.Nodes, run.Phase); ok && node.Connector != "" {
			connector = node.Connector
		}
		node := NodeView{Name: "rollback", Phase: run.Phase, Unit: schemelib.NodeUnitConnectops,
			Connector: connector, Op: op, Params: params}
		return &spawnReq{kind: spawnKindOps, run: *run, node: node}
	case RollbackPathInner: // auto+agent：既有 inner agent 通路读文档描述诊断回滚
		node := NodeView{Name: "rollback", Phase: run.Phase, Unit: schemelib.NodeUnitAgent,
			Executor: "inner", Op: "rollback", Params: params}
		return &spawnReq{kind: spawnKindInner, run: *run, node: node}
	default: // none（直修）/ ask / approval（人审按 Runbook）——无自动逆操作派发
		return nil
	}
}

// handleVerifyFailureLocked verify 失败出路统一判定（调用方持 r.mu，阶段③锁内复验后）：
//  1. onFail=retry-develop 且 LoopCount 未耗尽且声明表有该判断边 → 回退迁移（计入 advanced），
//     briefing 带失败上下文；
//  2. 否则 onFailed 退避（未到 maxAttempts）→ RetryAfter 门，下轮重审；
//  3. 次数耗尽 → rollback 四类分派 + onEscalate 策略（pause/finish-tick/continue）。
//
// 返回 true 表示发生了 retry-develop 迁移（advance 计数+1），spawnQ 收集回退落点的派发请求。
func (r *RunLog) handleVerifyFailureLocked(run *RunRecord, v VerifyVerdict, spawnQ *[]spawnReq, escQ *[]escalateNote) bool {
	// 零声明=既有行为面零翻转（builtin/旧对象原样保留，连轨迹都不添——与 G-09 gate 基线同口径）。
	if !run.Verification.Declared() && !run.OnFailed.Declared() && !run.OnEscalate.Declared() && !run.Rollback.Declared() {
		return false
	}
	run.Verify = &v // 判定随 run 留痕（放行/卡两形态都留——证据面；findings 明细随行供 briefing 投影）
	from := run.Phase
	// ⓪ verify-retry 预算（死循环治理）：同一 error finding 集合连续卡轮计数——集合不变
	//   =修复无进展，连续超预算即收口 failed + Escalate（history 行 verify-budget），不再
	//   无限「重审→重修→重审」。集合变化（指纹不同）=修复有进展，清零重计。预算优先于
	//   retry-develop/退避——防「修不动」的循环烧会话。无 error findings（纯 unbound 卡）不
	//   入预算（unbound 是装配缺口，升级走②③既有通路）。
	if fp := v.Fingerprint(); fp != "" {
		if fp == run.Retry.VerifyFingerprint {
			run.Retry.VerifyRetries++
		} else {
			run.Retry.VerifyFingerprint = fp
			run.Retry.VerifyRetries = 1
			run.Retry.VerifyUnfixable = false // 集合变化=修复有进展：新集合不继承旧判定（#320）
		}
		if run.Retry.VerifyRetries >= run.Verification.VerifyRetriesBudget() {
			// #320 短路收口：同一集合连续预算轮数完全无变化=不可修复类 findings（被排除
			// 类/备份产物等代码面修不动项）——不再重审不再发修复，按既有收口语义落失败
			// 终态；摘要如实标注「不可修复/非修复完成」，绝不上报成修复达成。
			run.Retry.VerifyUnfixable = true
			summary := v.FindingsSummary(8)
			reason := "verify-retry 预算超限：同一 findings 集合连续 " +
				strconv.Itoa(run.Retry.VerifyRetries) + " 轮未收敛（maxVerifyRetries=" +
				strconv.Itoa(run.Verification.VerifyRetriesBudget()) + "）——判定不可修复类" +
				"（排除类/备份产物等代码面修不动项），不再重审，按失败收口（非修复完成）| " + summary
			histAppend(run, from, from, "verify-budget")
			if len(run.History) > 0 {
				run.History[len(run.History)-1].Note = reason
			}
			// #353 节点终态判定结论入稿：预算超限=不可修复类收口判定结论随 run 可复盘。
			landNodeVerdict(run, verifyVerdictNode(run), "verify-budget", reason)
			run.Status = RunFailed
			run.SuspendWhy = ""
			// Escalate 直接上报（#259 join 预算同款——不经 applyEscalateLocked 的 pause 侧轨，
			// 失败终态即终态；target/notify 沿 onFailed.escalate 声明）。
			*escQ = append(*escQ, escalateNote{run: *run, reason: reason,
				target: run.OnFailed.EscalateTarget(), notify: run.OnEscalate.Notify})
			if r.opts.Store != nil {
				persistAppend("run verify-retry 预算超限终态", r.opts.Store.AppendRun(runToRow(*run)))
			}
			return false
		}
	}
	// ① retry-develop 回退（#39）——briefing 随 findings 明细（修复会话知道修什么）。
	if run.Verification.OnFailWord() == EdgeRetryDevelop && run.Retry.LoopCount < run.Verification.RetryLoops() {
		if next, ok := stepByTable(run.Transitions, from, EdgeRetryDevelop); ok && next != from {
			run.Retry.LoopCount++
			brief := retryBrief(run.Retry.LoopCount, v.Note, run.Verification.ConditionsForMode(), v.AuditID, v.FindingLines(8))
			// #332 提速第二招：第 ≥2 轮重修带会话续接形态——修复会话续接前轮上下文增量
			// 修复，不再轮间无复用地整任务重跑（3×(spawn+会话) 串行的直接病灶）。
			if cont := retryBriefWithContinuation(run.Retry.LoopCount, *run); cont != "" {
				brief += " | " + cont
			}
			// 落点复用既有 landAfterAdvanceLocked（service/ops 节点挂起+派发/普通相位迁移），
			// 再把其迁移轨迹行改写为 retry-develop + briefing（一次迁移一行，不双写）。
			if sp := r.landAfterAdvanceLocked(run, next); sp != nil {
				*spawnQ = append(*spawnQ, *sp)
			}
			if len(run.History) > 0 {
				run.History[len(run.History)-1].On = EdgeRetryDevelop
				run.History[len(run.History)-1].Note = brief
			}
			// #353 节点终态判定结论入稿：retry-develop 回退判定结论（第几轮/修什么）随 run 可复盘。
			landNodeVerdict(run, verifyVerdictNode(run), "retry-develop", brief)
			run.Retry.FailureAttempts = 0
			run.Retry.RetryAfter = ""
			if r.opts.Store != nil {
				persistAppend("run retry-develop 回退", r.opts.Store.AppendRun(runToRow(*run)))
			}
			return true
		}
	}
	// ② onFailed 退避（H2）
	reason := "验收失败升级：" + v.Note
	if run.OnFailed.MaxAttempts <= 0 || run.Retry.FailureAttempts < run.OnFailed.MaxAttempts {
		run.Retry.FailureAttempts++
		if d := run.OnFailed.BackoffFor(run.Retry.FailureAttempts - 1); d > 0 {
			run.Retry.RetryAfter = time.Now().Add(d).Format(time.RFC3339Nano)
		}
		histAppend(run, from, from, "verify-blocked")
		if len(run.History) > 0 {
			run.History[len(run.History)-1].Note = v.Note
		}
		// #353 节点终态判定结论入稿：卡 Verify 判定结论（failures 明细行）随 run 可复盘。
		landNodeVerdict(run, verifyVerdictNode(run), "verify-blocked", v.Note+"\n"+strings.Join(v.FindingLines(8), "\n"))
		if r.opts.Store != nil {
			persistAppend("run 验收阻断退避", r.opts.Store.AppendRun(runToRow(*run)))
		}
		return false
	}
	// ③ 耗尽：回滚四类分派 + 升级策略（H3/#42）
	reason += " | maxAttempts=" + strconv.Itoa(run.OnFailed.MaxAttempts)
	if sp := r.rollbackForLocked(run, reason); sp != nil {
		*spawnQ = append(*spawnQ, *sp)
	}
	if note := r.applyEscalateLocked(run, reason); note != nil {
		*escQ = append(*escQ, *note)
	}
	if r.opts.Store != nil {
		persistAppend("run 失败升级", r.opts.Store.AppendRun(runToRow(*run)))
	}
	return false
}
