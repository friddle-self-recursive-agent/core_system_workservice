// run_signal.go —— run 信号续行面（R-ENG-7 run.go 行数收口纯搬家：ResumeSignal 审批信号/
// ServiceSignal service 完成信号/OpsSignal connectops 回执信号三通路及其私有 helper——
// 零语义变化，同 *RunLog 接收者。2026-11-29 拆分）。
package workflow

import (
	"fmt"
	"strings"
	"time"
)

// ResumeSignal 审批信号的 run 域迁移判定（挂起-恢复首段 v0.24，workflows 规则 13）——
// v0.25 显式迁移表首段起批准/驳回迁移判定走声明表查表（stepByTable，规则 14：批准/驳回
// 边=表行先例，物化随 spec 携带在 run 投影上）：
// 审批信号族事件按 involved=Workflow 对象引用寻径，作用于该锚**最新 run**（环内该锚
// 最大 Run 序号=当前 run）。判定三层：审批提升=相位落闸锚挂起（声明无闸锚=零动作）；
// 批准=查表命中审批边（闸锚 on=ApprovalGranted）续行（恢复，status 翻回 running）；
// 驳回=查表命中驳回边（闸锚 on=ApprovalRejected → 终点锚 Failed，非相邻行）终态。
// 零动作防御面：非审批信号族/involved 非 Workflow 引用（未携带 targetRun 时）/相位未投影
// （未声明 phases 的 object 源无从迁移——v0.28 起声明了 phases 的对象 run 参与审批信号判定）/
// 终态/非挂起态无可恢复/锚无 run——一律原样保留。
// 缺口可见（issue #65）：TargetRun>0 时 run 序号=一等锚（involved 退化为可选一致性校验），
// 结构性零作用（无锚/目标 run 不存在/锚不符/无迁移边）累加 SignalMissed 并回调 OnSignalMissed，
// 不再静默吞掉批准（run 挂到审批超时闸被误判为「人未批」）。
// 幂等同轮：审批提升对已挂起 run 重复到达=零动作（已是闸锚挂起态）。
func (r *RunLog) ResumeSignal(rec TriggerRecord) {
	action, ok := approvalSignal(rec.Type)
	if !ok {
		return
	}
	// 定向锚提升为一等锚（issue #65）：TargetRun>0 时按 run 序号定位，involved 不再是
	// 通行前置——per-run 批准不应强制调用方知道 Workflow/<scope>/<name> 形态。involved
	// 若恰为合法 Workflow 锚则退化为一致性校验（锚不符=不作用）；空/非锚形态=跳过锚比对，
	// 只按序号定位。TargetRun=0 保持既有 involved 寻径口径（无锚=零作用，但回执可见不静默）。
	target := rec.TargetRun
	var name string
	if target > 0 {
		name, _ = workflowRefOf(rec.Involved)
	} else {
		name, ok = workflowRefOf(rec.Involved)
		if !ok {
			r.reportSignalMiss(rec, "involved 非 Workflow 锚且未携带 targetRun 定向")
			return
		}
	}
	r.mu.Lock()
	var judgeQ []spawnReq // 审批提升触发的实际判决决派发（出锁后 dispatch）
	var grantQ []grantReq // T-SEC-01b 人工批准授权记账（锁内收集、出锁 Grant——实现侧可走文件 IO）
	var missReason string // 零作用原因（出锁后上报，缺口可见不静默）
	var hit bool          // 命中并完成迁移（命中即 return，defer 据此决定是否上报 miss）
	var needQ []RunRecord // issue #168：审批信号迁移后的新挂起闸锚（出锁同轮上报 ApprovalNeeded）
	defer func() {
		r.collectApprovalNeededLocked(&needQ)
		r.mu.Unlock()
		for _, sp := range judgeQ {
			r.dispatchSpawnReq(sp)
		}
		for _, g := range grantQ {
			by := rec.Actor
			if by == "" {
				by = "human"
			}
			r.opts.Authorizations.Grant(g.wf, g.action, 0, by) // rv 由实现侧现读（引擎不载 rv）
		}
		r.notifyApprovalNeeded(needQ)
		if !hit && missReason != "" {
			r.reportSignalMiss(rec, missReason)
		}
	}()
	for i := len(r.ring) - 1; i >= 0; i-- {
		run := &r.ring[i]
		if target > 0 && run.Run != target {
			continue
		}
		if name != "" && run.Workflow != name {
			// 定向 run 携带了合法 involved 锚却与 run 本体不符——锚不符即零作用（显式回执）。
			if target > 0 {
				missReason = fmt.Sprintf("targetRun=%d 的 workflow=%q 与事件 involved 锚=%q 不符", target, run.Workflow, name)
			}
			continue
		}
		if run.operatorPaused || run.Status == RunQueued {
			continue
		}
		// escalate-pause 恢复先于相位投影检查（重启恢复的 run 行不落 phases——object 源
		// 声明面是权威；EscalateResume 用 Retry.PausedFrom 还原，零 phases 依赖）。
		if action == "resume" && run.Status == RunSuspended && run.SuspendWhy == SuspendEscalate && Phase(run.Phase) == Paused {
			if r.escalateResumeLocked(run.Run) {
				hit = true
				return
			}
			continue // EscalateResume 拒绝（前置态不符）=继续扫描
		}
		// #318 escalate-pause 驳回收口：升级停等 run 的驳回=终止（不还原 PausedFrom 续行——
		// 驳回语义=人裁「不要继续」）。前置态与 EscalateResume 同一四元组；落 Failed 终态 +
		// run-escalate-rejected 轨迹行（人工裁决留痕）+ 通知父 join（子 run 终态→父 join 同款）。
		if action == "reject" && run.Status == RunSuspended && run.SuspendWhy == SuspendEscalate && Phase(run.Phase) == Paused {
			actor := rec.Actor
			if actor == "" {
				actor = rec.Source
			}
			if actor == "" {
				actor = "human"
			}
			histAppend(run, run.Phase, string(Failed), EdgeEscalateRejected)
			last := &run.History[len(run.History)-1]
			last.Actor = actor
			if rec.Note != "" {
				last.Note = truncateRunNote(rec.Note)
			}
			appendInterventionLocked(run, HumanIntervention{
				Kind:     InterventionApprovalRejected,
				Phase:    run.Phase,
				Actor:    actor,
				At:       last.At,
				Decision: "驳回升级停等（终态）",
				Content:  rec.Note,
				EventID:  rec.EventID,
			})
			run.Phase, run.Status, run.SuspendWhy = string(Failed), RunFailed, ""
			r.clearApprovalNeededLocked(run.Run) // #168(5)：终态清旧代次
			r.notifyParentLocked(run)            // 子 run 终态→父 join（#6）
			if r.opts.Store != nil {
				persistAppend("run 升级停等驳回终态", r.opts.Store.AppendRun(runToRow(*run)))
			}
			hit = true
			return
		}
		if len(run.Phases) == 0 {
			continue // 相位未投影（未声明 phases 的 object 源）无从迁移
		}
		switch action {
		case "suspend": // 审批提升：相位落闸锚挂起（终态/已挂起=零动作；声明无闸锚=零动作；auto 盲放行不挂起；agent 挂 judge=实际判决决）
			if r.gateAutoPass(run.ApprovalMode) {
				return
			}
			if run.Status == RunFailed || run.Status == RunSuspended ||
				!containsPhase(run.Phases, string(AwaitingApproval)) {
				return
			}
			histAppend(run, run.Phase, string(AwaitingApproval), SignalSuspend)
			run.Phase, run.Status = string(AwaitingApproval), RunSuspended
			if r.selfApproveMode(run.ApprovalMode) {
				if sp := r.beginSelfApproveLocked(run); sp != nil {
					judgeQ = append(judgeQ, *sp)
				}
			}
		case "resume": // 批准：查表命中审批边（闸锚 on=ApprovalGranted）沿表续行（非挂起态=继续扫描更旧 run——同锚最新 run 已终态时不挡旧挂起 run 的恢复；表无批准边=零动作防御）
			// escalate-pause 恢复在环扫描前段（相位投影检查之前——重启恢复行无 phases）。
			// #146 批闸闭环：定向批准落在派发挂起父 run（suspendWhy=fanout）时，批准事件
			// 必须驱动 fanout resume——把该父 run 名下闸锚挂起的子 run 沿各自声明表的批准边
			// 续行（幂等），并在全部子 run 终态时同轮完成 join。此前批准只作用 AwaitingApproval
			// 本尊，父 run 的子流程无人续跑、15m+ 停留 suspended（run412 实际）。
			if run.Status == RunSuspended && run.SuspendWhy == SuspendFanout {
				if r.resumeFanoutApprovalsLocked(run) {
					hit = true
					return
				}
				missReason = fmt.Sprintf("run %d 派发挂起无闸锚子 run 可续行", run.Run)
				continue
			}
			if run.Status != RunSuspended || Phase(run.Phase) != AwaitingApproval {
				continue
			}
			next, ok := stepByTable(run.Transitions, run.Phase, SignalResume)
			if !ok {
				missReason = fmt.Sprintf("run %d 相位 %q 无 %s 迁移边", run.Run, run.Phase, SignalResume)
				return
			}
			histAppend(run, run.Phase, next, SignalResume)
			actor := rec.Actor
			if actor == "" {
				actor = rec.Source
			}
			if actor == "" {
				actor = "human"
			}
			ivKind := InterventionApprovalGranted
			ivDecision := "批准通过"
			if rec.DelegatedBy != "" {
				ivKind = InterventionApprovalDelegated
				ivDecision = "代批通过"
			}
			last := &run.History[len(run.History)-1]
			last.Actor = actor
			if rec.Note != "" {
				last.Note = truncateRunNote(rec.Note)
			} else if rec.DelegatedBy != "" {
				last.Note = truncateRunNote("代批通过（代 " + rec.DelegatedBy + "）")
			}
			appendInterventionLocked(run, HumanIntervention{
				Kind:        ivKind,
				Phase:       run.Phase,
				Actor:       actor,
				DelegatedBy: rec.DelegatedBy,
				At:          last.At,
				Decision:    ivDecision,
				Content:     rec.Note,
				EventID:     rec.EventID,
			})
			run.Phase = next
			run.Status = RunRunning              // 闸锚续行落点非闸锚（序列无连续闸锚防御：若落闸锚再挂起）
			r.clearApprovalNeededLocked(run.Run) // #168(5)：离开闸锚即清旧挂起代次（重挂=新代次重新上报）
			// T-SEC-01b 人工批准记账（出锁回调——Grant 实现侧可走文件 IO）：人批=授权记忆
			// 入库（同键 rv 变更后重批=本通路刷新）。声明关闭（firstGrantMemory=false）不记。
			if r.opts.Authorizations != nil && firstGrantMemoryEnabled(run.ApprovalPolicy) {
				grantQ = append(grantQ, grantReq{wf: run.Workflow, action: grantActionFor(run.Workflow, run.Type)})
			}
			if Phase(next) == AwaitingApproval {
				run.Status = RunSuspended
			}
		case "reject": // 驳回：查表命中驳回边（闸锚 on=ApprovalRejected → 侧轨终点锚 Failed——表的首处非相邻行）终态（非挂起态=继续扫描更旧 run——同 resume 口径；表无驳回边=零动作）
			if run.Status != RunSuspended {
				continue
			}
			to, ok := stepByTable(run.Transitions, run.Phase, SignalReject)
			if !ok {
				missReason = fmt.Sprintf("run %d 相位 %q 无 %s 迁移边", run.Run, run.Phase, SignalReject)
				return
			}
			histAppend(run, run.Phase, to, SignalReject)
			actor := rec.Actor
			if actor == "" {
				actor = rec.Source
			}
			if actor == "" {
				actor = "human"
			}
			last := &run.History[len(run.History)-1]
			last.Actor = actor
			if rec.Note != "" {
				last.Note = truncateRunNote(rec.Note)
			}
			appendInterventionLocked(run, HumanIntervention{
				Kind:        InterventionApprovalRejected,
				Phase:       run.Phase,
				Actor:       actor,
				DelegatedBy: rec.DelegatedBy,
				At:          last.At,
				Decision:    "驳回终止",
				Content:     rec.Note,
				EventID:     rec.EventID,
			})
			run.Phase, run.Status = to, RunFailed
			r.clearApprovalNeededLocked(run.Run) // #168(5)：驳回终态清旧代次（run 重挂=新代次）
			r.notifyParentLocked(run)            // 子 run 驳回终态→父 join（#6）
		}
		// 写穿透（R-ENG §1）：审批信号迁移同步 upsert（可演化投影——恢复取迁移后形态）。
		if r.opts.Store != nil {
			persistAppend("run 迁移", r.opts.Store.AppendRun(runToRow(*run)))
		}
		hit = true
		return // 只作用当前 run（最新命中即返回）
	}
	if target > 0 && missReason == "" {
		missReason = fmt.Sprintf("targetRun=%d 无匹配挂起 run（不在环内或相位未投影）", target)
	}
}

// resumeFanoutApprovalsLocked #146 派发批准续行内核（调用方持 r.mu）：批准信号定向到
// fanout 挂起父 run 时，把其名下所有闸锚（AwaitingApproval）挂起的子 run 沿各自声明表的
// ApprovalGranted 边续行；已续行/终态子 run 零动作（幂等——重复批准不重复迁移），全子 run
// 终态则同轮完成父 join。返回是否有迁移发生（无动作=调用方继续扫描更旧 run / 报 miss）。
func (r *RunLog) resumeFanoutApprovalsLocked(parent *RunRecord) bool {
	changed := false
	for i := range r.ring {
		child := &r.ring[i]
		if child.operatorPaused || child.ParentRun != parent.Run || child.Status != RunSuspended || Phase(child.Phase) != AwaitingApproval {
			continue
		}
		next, ok := stepByTable(child.Transitions, child.Phase, SignalResume)
		if !ok {
			continue // 子流程无批准边=零动作防御（不即兴越迁）
		}
		histAppend(child, child.Phase, next, SignalResume)
		child.Phase = next
		child.Status = RunRunning
		if Phase(next) == AwaitingApproval {
			child.Status = RunSuspended // 连续闸锚防御
		}
		if r.opts.Store != nil {
			persistAppend("run 派发子 run 批准续行", r.opts.Store.AppendRun(runToRow(*child)))
		}
		changed = true
	}
	if r.fanoutCompleteLocked(parent) {
		if r.opts.Store != nil {
			persistAppend("run 派发批准 join 续行", r.opts.Store.AppendRun(runToRow(*parent)))
		}
		changed = true
	}
	return changed
}

// reportSignalMiss 审批信号零作用上报（issue #65：缺口可见不静默，R-ENG 可用性准则）：
// 累加 SignalMissed 计数（GET /v1/workflows/runs 可查）+ 锁外调用可选钩子（装配层可回执
// warn 事件，dedup=eventId）。nil 钩子=既有行为面零翻转，只计数不翻转任何 run 迁移。
func (r *RunLog) reportSignalMiss(rec TriggerRecord, reason string) {
	r.mu.Lock()
	r.signalMissed++
	r.mu.Unlock()
	if r.opts.OnSignalMissed != nil {
		r.opts.OnSignalMissed(rec, reason)
	}
}

// ServiceSignal service 完成信号的 run 域续行判定（2026-11-27 service session 裁决——
// serviceexec.go；hub 按可选能力接口 ServiceSignalSink 转发，cored 装配的桥在翻完启动投影
// 终态后转交本入口并携带会话锚）。匹配口径与 ResumeSignal 同款：service 信号族事件按
// involved=Workflow 对象引用寻径，作用于该锚**最新挂起 run**（TargetRun>0=定向覆盖）中
// SuspendWhy=service 的当前 run；命中=沿轨迹落续行行（on=service-resume，SessionID=会话锚
// 回执——真实会话锚在续行行留痕）、status 翻回 running（SuspendWhy 清空），下轮 Advance
// 沿表续行（落点若又是 service 节点=下轮再挂起再启动——developer-system→verify 链式通路）。
// 零动作防御面：非本族事件/involved 非 Workflow 引用/锚无 run/非 service 挂起态（含审批
// 挂起——approval 归 ResumeSignal 管辖）/已续行（重复完成信号幂等 noop）一律原样保留。
// session 参数=启动投影回执的会话锚（空=诚实缺席，续行行不带会话锚不编造）；非空时
// 同轮回填 run.SessionID（#5 执行面红线——run 卡 sessionId 不再是空运行空词，查询面
// GET /v1/workflows/runs 与 history 行同源可见）。involved 无 Workflow 锚但带 TargetRun
// 的（子流程 service 会话完成事件 involved 常为 Repository/<repo>#<N>——spawn 载荷 involved
// 原样回传）按定向 run 序号匹配，防子 run 因锚形态不符永久挂起。
func (r *RunLog) ServiceSignal(rec TriggerRecord, session string) {
	if !isServiceSignalType(rec.Type) {
		return
	}
	name, hasAnchor := workflowRefOf(rec.Involved)
	if !hasAnchor && rec.TargetRun <= 0 {
		return
	}
	// 判断分叉派发队列（锁内收集出锁派发——decision 边落点=service/ops 节点时与 Advance
	// 同一挂起-派发落面；2026-11-28 用户裁决「跳过这一步可以在workflow做分叉」）。
	var forkQ []spawnReq
	defer func() {
		r.mu.Unlock()
		for _, sp := range forkQ {
			r.dispatchSpawnReq(sp)
		}
	}()
	r.mu.Lock()
	target := rec.TargetRun
	for i := len(r.ring) - 1; i >= 0; i-- {
		run := &r.ring[i]
		if target > 0 && run.Run != target {
			continue
		}
		if len(run.Phases) == 0 {
			continue // 相位未投影无从续行
		}
		if hasAnchor && run.Workflow != name {
			continue
		}
		if run.Status != RunSuspended || run.SuspendWhy != SuspendService {
			continue // 非 service 挂起态（审批挂起/终态/在途）不作用——继续扫描更旧 run
		}
		if pendingPrerequisite(*run) != "" {
			continue
		}
		if run.Consumed(rec) {
			return
		}
		terminalBlocked := verifyShortCircuitNode(run, run.Phase) && (strings.EqualFold(strings.TrimSpace(rec.Decision), "blocked") || strings.EqualFold(strings.TrimSpace(rec.Verdict), "blocked"))
		if terminalBlocked {
			rec.Decision = "blocked"
		}
		decision, bindings, err := resolveReceipt(run, rec.Decision, nil)
		if _, declared := stepByTable(run.Transitions, run.Phase, rec.Decision); err != nil && (!terminalBlocked || declared) {
			histAppend(run, run.Phase, run.Phase, "service-error")
			run.History[len(run.History)-1].Note = err.Error()
			if r.opts.Store != nil {
				persistAppend("rejected receipt", r.opts.Store.AppendRun(runToRow(*run)))
			}
			return
		}
		if err == nil {
			rec.Decision = decision
		}
		histAppend(run, run.Phase, run.Phase, EdgeServiceSpawnResume)
		run.History[len(run.History)-1].Receipt = receiptKey(rec)
		if session != "" {
			run.History[len(run.History)-1].SessionID = session
			run.SessionID = session // #5：run 投影回填真会话锚（持久写穿透在下方同轮落行）
		}
		run.Status = RunRunning
		run.SuspendWhy = ""
		// 判断分叉（2026-11-28 用户裁决）：回执携带 decision 词且当前相位有该判断边 →
		// 立即沿判断边走（迁移行 on=<判断词>——与机械 advance 行分词可对账）；落点=执行
		// 单元节点则同一挂起-派发落面（forkQ 出锁派发）。未命中/未携带=纯续行（机械
		// advance 兜底——默认路径不动）。
		// A verification session may finish cleanly while rejecting the work.
		// Missing decision edges must not implicitly turn blocked into advance.
		if verifyShortCircuitNode(run, run.Phase) && (strings.EqualFold(strings.TrimSpace(rec.Decision), "blocked") ||
			strings.EqualFold(strings.TrimSpace(rec.Verdict), "blocked")) {
			rec.Decision = "blocked"
			next, declared := stepByTable(run.Transitions, run.Phase, rec.Decision)
			if !declared || next == run.Phase {
				const note = "验收受阻，未声明 blocked 路径，详见会话回执"
				run.Verify = &VerifyVerdict{OK: false, Note: note}
				run.Status = RunFailed
				run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: "verify-blocked", At: stampNano(time.Now()), SessionID: session, Note: note})
				r.notifyParentLocked(run)
				if r.opts.Store != nil {
					persistAppend("verify blocked", r.opts.Store.AppendRun(runToRow(*run)))
				}
				return
			}
		}
		if d := rec.Decision; d != "" {
			if next, ok := stepByTable(run.Transitions, run.Phase, d); ok && next != run.Phase {
				run.History = append(run.History, HistoryRow{From: run.Phase, To: next, On: d, Bindings: bindings, At: stampNano(time.Now())})
				run.Phase = next
				// #291 根因⑥：blocked 子流程不再白跑 verify 会话——上游（develop/执行会话）
				// 回执 verdict=blocked 时落点恰为 verify 族 service 节点（verify/acceptance/
				// audit），无产物可验：verify 短路入库（Verify 判定投影+history 注记+显式失败
				// 终态、父 join 如实计），不派发 verify 会话（此前白跑一个必 blocked 的会话，
				// token 全损）。
				if isBlockedDecisionWord(d) && verifyShortCircuitNode(run, next) {
					at := stampNano(time.Now())
					note := "上游 blocked 无产物可验——verify 会话短路（#291 根因⑥）"
					run.History = append(run.History, HistoryRow{From: next, To: next, On: "verify-short-circuit", At: at, Note: note})
					run.Verify = &VerifyVerdict{OK: false, Note: note}
					run.Status = RunFailed
					run.SuspendWhy = ""
					r.notifyParentLocked(run) // 子 run 失败终态→父 join（fanout #6——不永久卡父 run）
					if r.opts.Store != nil {
						persistAppend("run verify 短路", r.opts.Store.AppendRun(runToRow(*run)))
					}
					return
				}
				if sp := r.landAfterAdvanceLocked(run, next); sp != nil {
					forkQ = append(forkQ, *sp)
				}
			}
		}
		// 写穿透（R-ENG §1）：续行同步 upsert（可演化投影——恢复取续行后形态）。
		if r.opts.Store != nil {
			persistAppend("run service 续行", r.opts.Store.AppendRun(runToRow(*run)))
		}
		return
	}
}

// OpsSignal connectops op 完成回执续行（2026-11-28 opsrun.go——进程内直接调用，不走事件面：
// 完成源与引擎同进程，service 完成源在宿主进程故走事件注入，两路径各自的诚实边界）。
// ok=true → 续行（history 行 on=connectops-resume，Note=结果摘要）；ok=false → 保持挂起
// （history 行 on=connectops-error，Note=显式错误——缺口可见不静默，service 失败同口径）。
// decision 判断词（2026-11-28 分叉裁决——op 结果 JSON decision 字段；语义同 ServiceSignal）。
func (r *RunLog) OpsSignal(run int64, workflowName, note string, ok bool, decision string) {
	r.OpsSignalEvidence(run, workflowName, note, "", ok, decision)
}

// OpsSignalEvidence 带失败/派发证据的 connectops 回执（issue #244：失败即证据）。语义同
// OpsSignal；evidence=history 行结构化证据（connector/op/params/原始错误），空=既有形态。
func (r *RunLog) OpsSignalEvidence(run int64, workflowName, note, evidence string, ok bool, decision string) {
	r.opsSignal(run, workflowName, nil, note, evidence, ok, decision, nil)
}

func (r *RunLog) CompleteOps(attempt RunRecord, note, evidence string, ok bool, decision string, artifacts []NodeArtifact) {
	r.opsSignal(attempt.Run, attempt.Workflow, &attempt, note, evidence, ok, decision, artifacts)
}

func (r *RunLog) opsSignal(run int64, workflowName string, attempt *RunRecord, note, evidence string, ok bool, decision string, artifacts []NodeArtifact) {
	r.mu.Lock()
	var spawn *spawnReq
	defer func() {
		r.mu.Unlock()
		if spawn != nil {
			r.dispatchSpawnReq(*spawn)
		}
	}()
	for i := len(r.ring) - 1; i >= 0; i-- {
		rg := &r.ring[i]
		if run > 0 && rg.Run != run {
			continue
		}
		if rg.Workflow != workflowName || len(rg.Phases) == 0 {
			continue
		}
		if rg.Status != RunSuspended || rg.SuspendWhy != SuspendOps {
			continue // 非 connectops 挂起态（审批挂起/终态/在途）不作用——继续扫描更旧 run
		}
		if pendingPrerequisite(*rg) != "" {
			continue
		}
		if !matchesOps(*rg, attempt, note, evidence) {
			return
		}
		var bindings map[string]string
		if ok {
			var err error
			decision, bindings, err = resolveReceipt(rg, decision, artifacts)
			if err != nil {
				ok = false
				note = err.Error()
			} else {
				for _, a := range artifacts {
					recordArtifactOnRun(rg, a)
				}
			}
		}
		edge := EdgeOpsResume
		if !ok {
			edge = EdgeOpsError
		}
		histAppend(rg, rg.Phase, rg.Phase, edge)
		rg.History[len(rg.History)-1].Note = note
		rg.History[len(rg.History)-1].Evidence = evidence
		if ok {
			rg.Status = RunRunning
			rg.SuspendWhy = ""
			// 判断分叉（同 ServiceSignal——op 结果 decision 字段；命中判断边立即走+落点钩子）。
			if d := decision; d != "" {
				if next, ok2 := stepByTable(rg.Transitions, rg.Phase, d); ok2 && next != rg.Phase {
					rg.History = append(rg.History, HistoryRow{From: rg.Phase, To: next, On: d, Bindings: bindings, At: stampNano(time.Now())})
					rg.Phase = next
					spawn = r.landAfterAdvanceLocked(rg, next)
				}
			}
		}
		// 写穿透（R-ENG §1）：回执同步 upsert（可演化投影——恢复取回执后形态；失败态同样留账）。
		if r.opts.Store != nil {
			persistAppend("run connectops 回执", r.opts.Store.AppendRun(runToRow(*rg)))
		}
		return
	}
}

// OpsFatalEvidence 确定性失败回执（#259：无 worktree/零 diff 等错误重试一百次仍是零改动）。
// 与 OpsSignalEvidence(false) 的区别=**不进重试梯**：先落 connectops-error 保留显式错误，
// 同轮落 connectops-fatal 终态行并翻 failed；父 join 按失败如实计，不再等 15min
// connectops-retry + 15min connectops-timeout。调用方=装配层桥（ops_bridge 无 worktree 分支）。
func (r *RunLog) OpsFatalEvidence(run int64, workflowName, note, evidence string) {
	r.opsFatal(run, workflowName, nil, note, evidence)
}
func (r *RunLog) FailOps(attempt RunRecord, note, evidence string) {
	r.opsFatal(attempt.Run, attempt.Workflow, &attempt, note, evidence)
}
func (r *RunLog) opsFatal(run int64, workflowName string, attempt *RunRecord, note, evidence string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.ring) - 1; i >= 0; i-- {
		rg := &r.ring[i]
		if run > 0 && rg.Run != run {
			continue
		}
		if rg.Workflow != workflowName || len(rg.Phases) == 0 {
			continue
		}
		if rg.Status != RunSuspended || rg.SuspendWhy != SuspendOps {
			continue // 非 connectops 挂起态不作用——继续扫描更旧 run
		}
		if !matchesOps(*rg, attempt, note, evidence) {
			return
		}
		histAppend(rg, rg.Phase, rg.Phase, EdgeOpsError)
		rg.History[len(rg.History)-1].Note = note
		rg.History[len(rg.History)-1].Evidence = evidence
		histAppend(rg, rg.Phase, rg.Phase, EdgeOpsFatal)
		rg.History[len(rg.History)-1].Note = note + "（确定性失败：重试无意义，不进入 connectops-retry 梯子——#259）"
		rg.History[len(rg.History)-1].Evidence = evidence
		rg.Status = RunFailed
		rg.SuspendWhy = ""
		if r.opts.Store != nil {
			persistAppend("run connectops 确定性失败终态", r.opts.Store.AppendRun(runToRow(*rg)))
		}
		r.notifyParentLocked(rg) // 子 run 失败终态→父 join（不永久卡父 run）
		return
	}
}

// isBlockedDecisionWord 判断词是否 blocked 族（#291 根因⑥——会话回执 verdict/decision 形态
// 归一：normalizeWritebackVerdict 同族词 blocked/block/failed/failure；大小写不敏感）。
func isBlockedDecisionWord(d string) bool {
	return strings.Contains(strings.ToLower(d), "blocked")
}

// verifyShortCircuitNode 落点相位是否 verify 族 service 节点（#291 根因⑥短路面判据——
// verify/acceptance/audit 会话节点；非 service 节点或非验证族=零作用）。
func verifyShortCircuitNode(run *RunRecord, phase string) bool {
	node, ok := serviceNodeOf(run.Nodes, phase)
	if !ok {
		return false
	}
	switch node.Op {
	case "verify", "acceptance", "audit":
		return true
	}
	return false
}
