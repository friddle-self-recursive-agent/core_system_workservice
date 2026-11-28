// run_signal.go —— run 信号续行面（R-ENG-7 run.go 行数收口纯搬家：ResumeSignal 审批信号/
// ServiceSignal service 完成信号/OpsSignal connectops 回执信号三通路及其私有 helper——
// 零语义变化，同 *RunLog 接收者。2026-11-29 拆分）。
package workflow

import (
	"time"
)


// ResumeSignal 审批信号的 run 域迁移判定（挂起-恢复首段 v0.24，workflows 规则 13）——
// v0.25 显式迁移表首段起批准/驳回迁移判定走声明表查表（stepByTable，规则 14：批准/驳回
// 边=表行先例，物化随 spec 携带在 run 投影上）：
// 审批信号族事件按 involved=Workflow 对象引用寻径，作用于该锚**最新 run**（环内该锚
// 最大 Run 序号=现势 run）。判定三层：审批提升=相位落闸锚挂起（声明无闸锚=零动作）；
// 批准=查表命中审批边（闸锚 on=ApprovalGranted）续行（恢复，status 翻回 running）；
// 驳回=查表命中驳回边（闸锚 on=ApprovalRejected → 终点锚 Failed，非相邻行）终态。
// 零动作防御面：非审批信号族/involved 非 Workflow 引用/相位未投影（未声明 phases 的
// object 源无从迁移——v0.28 起声明了 phases 的对象 run 参与审批信号判定）/终态/
// 非挂起态无可恢复/锚无 run——一律原样保留（事件仍是留痕，迁移判定不命中不冒充动作）。
// 幂等同拍：审批提升对已挂起 run 重复到达=零动作（已是闸锚挂起态）。
func (r *RunLog) ResumeSignal(rec TriggerRecord) {
	action, ok := approvalSignal(rec.Type)
	if !ok {
		return
	}
	name, ok := workflowRefOf(rec.Involved)
	if !ok {
		return
	}
	r.mu.Lock()
	var judgeQ []spawnReq // 审批提升触发的真判决派发（出锁后 dispatch）
	defer func() {
		r.mu.Unlock()
		for _, sp := range judgeQ {
			r.dispatchSpawnReq(sp)
		}
	}()
	// 定向 run（TargetRun>0，console 批闸行携带）：只作用该序号 run——per-run 批准/驳回
	// 不再落到「同锚最新挂起 run」（多 run 同锚挂起时 UI 行与事件目标必须一致）。
	target := rec.TargetRun
	for i := len(r.ring) - 1; i >= 0; i-- {
		run := &r.ring[i]
		if target > 0 && run.Run != target {
			continue
		}
		if run.Workflow != name || len(run.Phases) == 0 {
			continue // 锚不符 / 相位未投影（未声明 phases 的 object 源）无从迁移
		}
		switch action {
		case "suspend": // 审批提升：相位落闸锚挂起（终态/已挂起=零动作；声明无闸锚=零动作；auto 盲放行不挂起；agent 挂 judge=真判决）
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
			if run.Status != RunSuspended || Phase(run.Phase) != AwaitingApproval {
				continue
			}
			next, ok := stepByTable(run.Transitions, run.Phase, SignalResume)
			if !ok {
				return
			}
			histAppend(run, run.Phase, next, SignalResume)
			run.Phase = next
			run.Status = RunRunning // 闸锚续行落点非闸锚（序列无连续闸锚防御：若落闸锚再挂起）
			if Phase(next) == AwaitingApproval {
				run.Status = RunSuspended
			}
		case "reject": // 驳回：查表命中驳回边（闸锚 on=ApprovalRejected → 侧轨终点锚 Failed——表的首处非相邻行）终态（非挂起态=继续扫描更旧 run——同 resume 口径；表无驳回边=零动作）
			if run.Status != RunSuspended {
				continue
			}
			to, ok := stepByTable(run.Transitions, run.Phase, SignalReject)
			if !ok {
				return
			}
			histAppend(run, run.Phase, to, SignalReject)
			run.Phase, run.Status = to, RunFailed
			r.notifyParentLocked(run) // 子 run 驳回终态→父 join（#6）
		}
		// 写穿透（R-ENG §1）：审批信号迁移同步 upsert（可演化投影——恢复取迁移后词形）。
		if r.opts.Store != nil {
			persistAppend("run 迁移", r.opts.Store.AppendRun(runToRow(*run)))
		}
		return // 只作用现势 run（最新命中即返回）
	}
}

// ServiceSignal service 完成信号的 run 域续行判定（2026-11-27 service session 裁决——
// serviceexec.go；hub 按可选能力接口 ServiceSignalSink 转发，cored 装配的桥在翻完拉起投影
// 终态后转交本入口并携带会话锚）。匹配口径与 ResumeSignal 同款：service 信号族事件按
// involved=Workflow 对象引用寻径，作用于该锚**最新挂起 run**（TargetRun>0=定向覆盖）中
// SuspendWhy=service 的现势 run；命中=沿轨迹落续行行（on=service-resume，SessionID=会话锚
// 回执——真实会话锚在续行行留痕）、status 翻回 running（SuspendWhy 清空），下拍 Advance
// 沿表续行（落点若又是 service 节点=下拍再挂起再拉起——developer-system→verify 链式通路）。
// 零动作防御面：非本族事件/involved 非 Workflow 引用/锚无 run/非 service 挂起态（含审批
// 挂起——approval 归 ResumeSignal 管辖）/已续行（重复完成信号幂等 noop）一律原样保留。
// session 参数=拉起投影回执的会话锚（空=诚实缺席，续行行不带会话锚不编造）。
func (r *RunLog) ServiceSignal(rec TriggerRecord, session string) {
	if !isServiceSignalType(rec.Type) {
		return
	}
	name, ok := workflowRefOf(rec.Involved)
	if !ok {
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
		if run.Workflow != name || len(run.Phases) == 0 {
			continue
		}
		if run.Status != RunSuspended || run.SuspendWhy != SuspendService {
			continue // 非 service 挂起态（审批挂起/终态/在途）不作用——继续扫描更旧 run
		}
		histAppend(run, run.Phase, run.Phase, EdgeServiceSpawnResume)
		if session != "" {
			run.History[len(run.History)-1].SessionID = session
		}
		run.Status = RunRunning
		run.SuspendWhy = ""
		// 判断分叉（2026-11-28 用户裁决）：回执携带 decision 词且当前相位有该判断边 →
		// 立即沿判断边走（迁移行 on=<判断词>——与机械 advance 行分词可对账）；落点=执行
		// 单元节点则同一挂起-派发落面（forkQ 出锁派发）。未命中/未携带=纯续行（机械
		// advance 兜底——默认路径不动）。
		if d := rec.Decision; d != "" {
			if next, ok := stepByTable(run.Transitions, run.Phase, d); ok && next != run.Phase {
				run.History = append(run.History, HistoryRow{From: run.Phase, To: next, On: d, At: stampNano(time.Now())})
				run.Phase = next
				if sp := r.landAfterAdvanceLocked(run, next); sp != nil {
					forkQ = append(forkQ, *sp)
				}
			}
		}
		// 写穿透（R-ENG §1）：续行同步 upsert（可演化投影——恢复取续行后词形）。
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
			continue // 非 connectops 挂起态（审批挂起/终态/在途）不作用——继续扫描更旧 run
		}
		edge := EdgeOpsResume
		if !ok {
			edge = EdgeOpsError
		}
		histAppend(rg, rg.Phase, rg.Phase, edge)
		rg.History[len(rg.History)-1].Note = note
		if ok {
			rg.Status = RunRunning
			rg.SuspendWhy = ""
			// 判断分叉（同 ServiceSignal——op 结果 decision 字段；命中判断边立即走+落点钩子）。
			if d := decision; d != "" {
				if next, ok2 := stepByTable(rg.Transitions, rg.Phase, d); ok2 && next != rg.Phase {
					rg.History = append(rg.History, HistoryRow{From: rg.Phase, To: next, On: d, At: stampNano(time.Now())})
					rg.Phase = next
					if sp := r.landAfterAdvanceLocked(rg, next); sp != nil {
						r.dispatchSpawnReq(*sp) // OpsSignal 调用方=桥 goroutine（非锁路径）——同步派发安全
					}
				}
			}
		}
		// 写穿透（R-ENG §1）：回执同步 upsert（可演化投影——恢复取回执后词形；失败态同样留账）。
		if r.opts.Store != nil {
			persistAppend("run connectops 回执", r.opts.Store.AppendRun(runToRow(*rg)))
		}
		return
	}
}