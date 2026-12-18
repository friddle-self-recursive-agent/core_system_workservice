// advance.go —— 相位推进器异步推进首段（v0.26——装配层定时驱动，workflow.md 规则 15）。
// v0.23 受理即启动（同步首步随受理同轮完成）；v0.26 起引擎在受理之后**逐段承接** run 相位
// 推进：装配层定时器（Advancer，patrol.Ticker 同款装配范式——生产者=装配层定时器，零新
// HTTP face，与写面开关分立：只读装配亦可开启）每轮调用 RunLog.Advance()，对环内每个当前
// run 执行**单步迁移判定**——查表落点复用 stepByTable（on=advance；判定器 v0.25 已表驱动，
// 本段只加驱动源不动判定器）。
//
// 落点语义=迁移判定落点的通用规则（v0.24 闸锚挂起第一层判定的推广——StartRun/ResumeSignal
// 同款落点口径）：
//   - 落闸锚（AwaitingApproval）→ 挂起（status=suspended——相位机等待外部审批信号）；
//   - 落终点锚（Failed）→ 终态（status=failed——RunFailed 词汇即迁移终点语义，非引擎失败）；
//   - 序列尾（无 advance 行命中）→ 零动作停（status 保持 running——诚实投影
//     「run 出现 ≠ 对账执行完毕」口径不变）。
//
// 零动作防御面：相位未投影（未声明 phases 的 object 源——零投影口径不稀释）、triggered、
// suspended（挂起面不前进——审批信号之前相位机等待）、failed（终态不迁移）一律原样保留；
// 每轮每 run 至多一步（逐段承接，不跳步不并发推进同 run）。缺省关断（interval=0）：缺省不改既有行为面，推进按部署显式开启
// （受理首步同步推进不受关断影响——v0.23 口径恒在）。
//
// G-09/G-12 Verify 硬 gate（v0.67）：推进路径的新增闸——run 试图离开 Verifying 相位先过
// VerifyGate（connectops-code-audit 接线，装配层恒挂接）：findings 非空/unbound=卡 Verify
// 不放行 + Escalate 上报；审核执行两阶段（锁外）不阻塞订阅主干。gate 未挂接=既有行为面
// 零翻转（能力增量不破既有推进语义——装配面收口在 cored）。
package workflow

import (
	"context"
	"fmt"
	"log"
	"time"
)

// Advance 异步推进入口（线程安全——RunLog.mu 已在；每轮一次，环内每 run 至多单步）。
// 返回本轮推进的 run 数（累计值随 RunState.Advances 投影可查——查询面观测点）。
// v0.32 刹车首段（workflows 规则 17）：推进轮变更上限——刹车闸挂接时，每轮对每锚的 run
// 相位变更数受生效刹车值约束（变更单元=run 相位变更留痕；上限只计实际迁移，序列尾零动作
// 不占额）；超限 run 本轮零动作、下轮续推（level-triggered 不丢轮；capped 计数可见）。
// 未挂接=零刹车既有行为面零翻转（基线保护）。
// G-09/G-12 Verify 硬 gate：run 试图**离开 Verifying 相位**（Verifying→后继 advance 行命中）
// 先过 gate（RunOptions.VerifyGate；nil=既有行为面零翻转）。审核执行在锁外（checker 时长
// 不持 run 锁——订阅主干/查询面不被阻塞）：两阶段推进=①锁内扫描即判类（无 gate 路径照旧
// 即时迁移；Verifying 出行候选快照）→②锁外逐候选审核→③锁内复验（同 run∧同相位∧同状态
// 才落迁移——竞态放弃本轮）+判定留痕写穿透。OK=false=卡 Verify（相位/状态原样保留，gated
// 计数可见，判定投影随 run 留痕）+ OnVerifyBlocked 锁外上报（Escalate——cored 装配）。
// diagFanoutJoin fanout join 诊断开关（runGovernance.debug.fanoutJoin 声明注入——
// SetDebugFlags 装配期/热刷新置位；2026-12-17 用户令「没有 env 不读 env」：env 形态作废）。
var diagFanoutJoin bool

// diagSweep sweep 扫描诊断开关（runGovernance.debug.sweep 声明注入——同上零 env）。
var diagSweep bool

// SetDebugFlags 注入诊断开关（cored 装配层随 sch.RunGovernance() 现读置位——Replace 后
// 下一轮重注即可热刷新）。
func SetDebugFlags(fanoutJoin, sweep bool) {
	diagFanoutJoin = fanoutJoin
	diagSweep = sweep
}

func (r *RunLog) Advance() int {
	// 阶段①：锁内扫描分类（即时迁移路径照旧；Verifying 出行候选=快照待审；service 落点
	// 启动请求锁内收集锁外派发——ServiceSpawner 非阻塞契约，serviceexec.go）。
	type gateCand struct {
		run RunRecord // 快照（锁外审核输入）
	}
	var cands []gateCand
	type deadProbeNote struct {
		run        RunRecord
		node       NodeView
		outcome    ProbeOutcome
		elapsed    time.Duration
		retireOnly bool // 死会话重试额度已尽直接终态时：写入后顺带收口旧 spawned 投影为 stale
	}
	var deadProbeQ []deadProbeNote // issue #337：pid 探活判死伴随队列（锁外先于 spawnQ 派发，防重复试覆盖死会话日志）
	var touched []int              // 阶段①已即时迁移的环内下标（写穿透 upsert）
	var spawnQ []spawnReq          // 阶段① service 落点启动请求（出锁后派发——非阻塞契约）
	var budgetQ []int              // #259 父 join 子流程预算候选（主循环后复核——子 run 同轮超时优先）
	var staleHuman []StaleDecision // issue #33：本轮僵尸回收首次上报 NeedsHuman 的决策（锁外发事件）
	advanced := 0
	var escQ []escalateNote     // #39/#42 升级/回滚上报（锁内收集、advance 出锁后逐条回调 OnEscalate）
	var cbQ []CircuitBreakNote  // 熔断进入/复断上报（T-ENG-01 §9f——锁内收集、出锁回调 OnCircuitBroken）
	var rbQ []RunBatchNote      // 每 10 条 run 终态批量上报（2026-12-05 用户令——锁内收集、出锁回调 OnRunBatch）
	var bugQ []bugDocNote       // BugDoc 收尾标记失效（T-ENG-01——锁内收集、出锁回调 OnBugDocInvalidate）
	mutated := map[string]int{} // 本轮每锚已发生迁移数（刹车闸挂接时生效）
	var needQ []RunRecord       // issue #168：本轮新落闸锚挂起 run（锁内收集、锁外发布 ApprovalNeeded）
	r.mu.Lock()
	// AwaitingApproval 僵尸 run 回收闸（issue #33——判定面挂接时每轮顺带一次性扫面）：
	// 人审挂起 ≥24h 且审批记录 rejected/invalid → 终态 failed（History 如实留痕）；≥72h
	// 无记录 → 落 NeedsHuman 上报标记并收集决策（保持挂起，锁外走事件链上报）。判定面
	// 缺席=零扫描零翻转；History 标记保证同一 run 只上报一次（不做事件风暴）。
	if r.opts.StaleApproval.Get != nil {
		rep := r.reapStaleLocked(time.Now(), r.opts.StaleApproval.Get, r.opts.StaleApproval.Thresholds, true)
		for _, d := range rep.Decisions {
			if d.Applied && d.Action == StaleNeedHuman {
				staleHuman = append(staleHuman, d)
			}
		}
	}
	for i := range r.ring {
		run := &r.ring[i]
		if r.prerequisitesInFlight[run.Run] {
			continue
		}
		// inner 挂起超时闸（2026-11-28 E2E 实际缺口三 + #127 无回执批量超时）：
		// SuspendWhy=inner-agent 挂起超限=实现侧调用已死（HTTP 无 deadline/网关黑洞）。
		// #127：超阈值先落 inner-retry 行（指数退避重派一次，重新计时）——重派留痕；
		// 再挂才 inner-timeout 失败终态。
		// 阈值宽于 LLM 重试窗口（15min——重试族合法耗时数分钟）。
		if run.Status == RunSuspended && run.SuspendWhy == SuspendInner && r.opts.InnerAgent != nil && innerSuspendedTooLong(run.History, innerSuspendTimeout) {
			node, ok := innerNodeOf(run.Nodes, run.Phase)
			if ok && innerRetryCount(run.History) < innerMaxRetries {
				at := stampNano(time.Now())
				attempt := innerRetryCount(run.History)
				ikey := lastInnerDispatchKey(run.History)
				if ikey == "" {
					ikey = InnerRequestID(*run, node) // 旧代 spawn 行无键=现算兜底
				}
				// #298：超时重派=新生代键（base#r<gen>）——重派必须真实产生新执行；
				// 「同键在途共享」只合并同 requestId 的并发调用，不吞超时重派（首派
				// 黑洞时重派被共享=永远无人执行，run 27222 实证）。同后缀键也使原会话
				// 迟到回执被 InnerDoneKeyed 键比对丢弃，不接管重派窗口。
				ikey = innerRetryKey(ikey, attempt+1)
				run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeInnerRetry, At: at, Note: "inner 无回执——指数退避后自动重派一次（缺口可见）", Evidence: ikey}) // #298：重派=新生代键（重派是新 requestId——真实执行不被同键在途共享吞）
				if r.opts.Store != nil {
					persistAppend("run inner 超时重派", r.opts.Store.AppendRun(runToRow(*run)))
				}
				r.innerRetried++
				spawnQ = append(spawnQ, spawnReq{kind: spawnKindInner, run: *run, node: node, retry: true, backoff: r.innerRetryBackoffFor(attempt)})
				continue
			}
			run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeInnerTimeout, At: stampNano(time.Now()), Note: "inner 执行挂起超限（LLM 调用无回执——重派后仍无回执，失败终态，缺口可见）"})
			run.Status = RunFailed
			if r.opts.Store != nil {
				persistAppend("run inner 超时终态", r.opts.Store.AppendRun(runToRow(*run)))
			}
			r.innerTimedOut++
			r.notifyParentLocked(run) // 子 run 失败终态→父 join（fanout #6）
			continue
		}
		// 审批挂起超时闸（issue #26——AwaitingApproval 挂起无 TTL 的清理）：批量派发下
		// approval-gate 对每个子 run 各挂一条审批，无人批的 run 长期悬停 AwaitingApproval，
		// inbox 越滚越大（ApprovalNeeded 积压 46 条实证）。对齐 inner-timeout 闸模式：
		// SuspendWhy 清空（不再是自动审批/人工窗口）+ 失败终态（缺口可见，不无限堆积）+
		// notifyParent（子 run 超时→父 join 不卡死）。阈值缺省 6h（RunOptions 可覆盖）。
		if run.Status == RunSuspended && Phase(run.Phase) == AwaitingApproval && approvalSuspendedTooLong(run.History, r.approvalTimeoutOf()) {
			at := stampNano(time.Now())
			note := "审批挂起超时（无人批——失败终态，缺口可见；inbox 不无限堆积）"
			run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeApprovalTimeout, At: at, Actor: "system:timeout", Note: note})
			appendInterventionLocked(run, HumanIntervention{
				Kind:     InterventionApprovalTimeout,
				Phase:    run.Phase,
				Actor:    "system:timeout",
				At:       at,
				Decision: "审批超时终止",
				Content:  note,
			})
			run.Status = RunFailed
			run.SuspendWhy = ""
			if r.opts.Store != nil {
				persistAppend("run 审批超时终态", r.opts.Store.AppendRun(runToRow(*run)))
			}
			r.notifyParentLocked(run)
			r.approvalTimedOut++
		}
		// connectops 挂起超时闸（2026-11-28 #27——connectops-error 后无人 resume、无自动
		// 重试闸致 run138 挂死 2h+、父 run join 永久等待）：SuspendWhy=connectops 挂起超
		// 阈值（同 inner 闸 15min 语义）→先自动重试一次（同相位再派发 RunOp，History 落
		// connectops-retry 锚重新计时）→再挂则失败终态（connectops-timeout 行，父 join 按
		// 失败如实计）。ConnectOpsRunner 缺席=零翻转既有行为面。
		restartInspect := run.restoredInspectAt != "" && r.canResumeInspect(run)
		run.restoredInspectAt = ""
		if run.Status == RunSuspended && run.SuspendWhy == SuspendOps && r.opts.ConnectOpsRunner != nil && (restartInspect || opsSuspendedTooLong(run.History, opsSuspendTimeout)) {
			node, ok := opsNodeOf(run.Nodes, run.Phase)
			if ok && opsRetryCount(run.History) < opsMaxRetries {
				at := stampNano(time.Now())
				retry := HistoryRow{From: run.Phase, To: run.Phase, On: EdgeOpsRetry, At: at, Note: "connectops 挂起超限——自动重试一次（缺口可见）"}
				if restartInspect {
					retry.Actor = "system:restart"
					retry.Note = "进程重启，重新采集只读节点 " + node.Name
					retry.Evidence = opsAnchorEvidence(node)
				}
				run.History = append(run.History, retry)
				if r.opts.Store != nil {
					persistAppend("run connectops 超时重试", r.opts.Store.AppendRun(runToRow(*run)))
				}
				spawnQ = append(spawnQ, spawnReq{kind: spawnKindOps, run: *run, node: node})
				continue
			}
			run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeOpsTimeout, At: stampNano(time.Now()),
				Note:     "connectops 挂起重试后仍无回执（或节点已失配）——失败终态，缺口可见",
				Evidence: opsTimeoutEvidence(node, run.History, opsRetryCount(run.History))})
			// #353 节点终态判定结论入稿：connectops 超时终态判定结论随 run 可复盘。
			landNodeVerdict(run, run.PhaseNodeOf(node.Name), "connectops-timeout", "connectops 挂起重试后仍无回执——失败终态 | "+opsTimeoutEvidence(node, run.History, opsRetryCount(run.History)))
			run.Status = RunFailed
			if r.opts.Store != nil {
				persistAppend("run connectops 超时终态", r.opts.Store.AppendRun(runToRow(*run)))
			}
			r.notifyParentLocked(run) // 子 run 失败终态→父 join（fanout #6）

			continue
		}
		// service 挂起 pid 探活先行闸（issue #337——回执链根因面修复）：宿主会话进程真死
		// 时 ServiceSessionCompleted 完成回执**永不**到达（#337 四例 28293/28367/28368/28546
		// 每例烧满挂起阈值+一次重试——死会话与活会话同形等满的吞吐拖累）。service 挂起超
		// probeInterval（缺省 5m，scheme runGovernance.service.probeInterval 可调）且在途启动
		// 投影带 pid:<n> 锚 → signal 0 探活：进程已死=当轮提前收口（与阈值闸同一套形态——
		// 一次重试额度未耗尽先 service-retry，耗尽即 service-timeout 终态；Evidence=探活
		// 死原因机读在案，死会话的最后输出由 #331 transcript 侧车面随收口落 SessionLog）；
		// 进程在场/锚缺席/非 pid 锚=零翻转走下方既有阈值路径（不误杀在途会话——探针只判
		// 确定死，活性疑义交回既有闸）。ServiceSpawnLog 投影读面缺席/无 spawned 投影=零作用。
		if run.Status == RunSuspended && run.SuspendWhy == SuspendService && r.opts.ServiceSpawns != nil {
			if outcome, elapsed, dead := r.serviceDeadProbeLocked(run); dead {
				node, ok := serviceNodeOf(run.Nodes, run.Phase)
				probeNode := node
				if !ok {
					probeNode = NodeView{Name: serviceNodeNameOf(run.Nodes, run.Phase), Phase: run.Phase}
				}
				if ok && serviceRetryCount(run.History) < serviceMaxRetries {
					at := stampNano(time.Now())
					run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeServiceRetry, At: at, Note: "service 会话 pid 探活=已死（早于挂起阈值收口——不等满 " + r.serviceTimeoutForRun(*run).String() + "）——旧死会话投影 stale 收口，自动 respawn 一次（新会话，#337/#413）", Evidence: outcome.Reason})
					r.emitServiceCheckpoint(*run) // #363 收割点留 checkpoint 稿，重派会话据此续跑
					if r.opts.Store != nil {
						persistAppend("run service 探活提前重试", r.opts.Store.AppendRun(runToRow(*run)))
					}
					// #413 第 3 项：自动 respawn 一等介入点留痕（形态沿用 manual-respawn）。
					appendInterventionLocked(run, HumanIntervention{Kind: InterventionAutoRespawn,
						Node: probeNode.Name, Phase: run.Phase, Actor: "workflow-engine",
						Decision: "自动 respawn 节点",
						Content:  "service 会话 pid 探活=已死——超时无回执自动 respawn（同节点再发一次 spawn，#413 第 3 项）"})
					r.serviceProbeRetried++
					deadProbeQ = append(deadProbeQ, deadProbeNote{run: *run, node: probeNode, outcome: outcome, elapsed: elapsed})
					spawnQ = append(spawnQ, spawnReq{kind: spawnKindService, run: *run, node: node, retry: true})
					continue
				}
				run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeServiceTimeout, At: stampNano(time.Now()), Note: "service 会话 pid 探活=已死：回执将永不到达（重试后仍死或节点已失配）——提前失败终态，缺口可见（#337 死会话不等满阈值）", Evidence: outcome.Reason})
				// #353 节点终态判定结论入稿：探活死会话提前终态判定结论随 run 可复盘。
				landNodeVerdict(run, run.PhaseNodeOf(probeNode.Name), "service-timeout", "service 会话 pid 探活=已死：回执将永不到达——提前失败终态（#337）| "+outcome.Reason)
				r.emitServiceCheckpoint(*run) // #363 终态亦留草稿（后续同 issue 重开可续跑）
				run.Status = RunFailed
				run.SuspendWhy = ""
				if r.opts.Store != nil {
					persistAppend("run service 探活提前终态", r.opts.Store.AppendRun(runToRow(*run)))
				}
				r.notifyParentLocked(run) // 子 run 失败终态→父 join（fanout #6——不永久卡父 run）
				r.serviceTimedOut++
				r.serviceProbeTimedOut++
				deadProbeQ = append(deadProbeQ, deadProbeNote{run: *run, node: probeNode, outcome: outcome, elapsed: elapsed, retireOnly: true})
				continue
			}
			// not-dead（探活对象缺席/非 pid 锚/进程在场）=零翻转走下方既有阈值路径。
		}
		// service 挂起超时闸（2026-11-29 issue #79——ServiceSignal 纯被动续行，会话异常终止
		// （句柄关闭/进程崩溃/宿主重启）不发完成信号，run253/254/262「flush on a closed
		// handle」后永久 suspendWhy=service 21min+ 不会自愈实证；#27 只覆盖 connectops）：
		// SuspendWhy=service 挂起超阈值（缺省 20min——RunOptions.ServiceSuspendTimeout 可配，
		// <=0 走缺省）→ 先自动重试一次（同节点再派发启动——新会话，History 落 service-retry
		// 锚重新计时）→ 再挂则失败终态（service-timeout 行，Note=会话无回执原因；父 join 按
		// 失败如实计——notifyParentLocked）。ServiceSpawns 缺席=
		// 零翻转既有行为面（nil 闸不作用——与 ops 闸同范式）。与 #39 retry-develop 不冲突：
		// 回退落 service 节点经 landAfterAdvanceLocked 正常挂起+派发，重试计数只在超时闸内
		// 累加且阈锚=末条起跑行，回退新 spawn 天然刷新起算点。
		if run.Status == RunSuspended && run.SuspendWhy == SuspendService && r.opts.ServiceSpawns != nil && serviceSuspendedTooLong(run.History, r.serviceTimeoutForRun(*run)) {
			node, ok := serviceNodeOf(run.Nodes, run.Phase)
			ev := r.serviceTimeoutProbeEvidenceLocked(run)
			if ok && serviceRetryCount(run.History) < serviceMaxRetries {
				at := stampNano(time.Now())
				run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeServiceRetry, At: at, Note: "service 会话挂起超限（无完成回执）——旧死会话投影 stale 收口，自动 respawn（同节点再发一次 spawn，同 manual-respawn 形态；#413 第 3 项）", Evidence: ev})
				r.emitServiceCheckpoint(*run) // #363 收割点留 checkpoint 稿，重派会话据此续跑
				if r.opts.Store != nil {
					persistAppend("run service 超时重试", r.opts.Store.AppendRun(runToRow(*run)))
				}
				// #413 第 3 项：spawn 超时无回执 → 自动 respawn 一等介入点留痕
				// （auto-respawn，形态沿用 manual-respawn；再超时 → service-timeout 失败终态）。
				if ok {
					appendInterventionLocked(run, HumanIntervention{Kind: InterventionAutoRespawn,
						Node: node.Name, Phase: run.Phase, Actor: "workflow-engine",
						Decision: "自动 respawn 节点",
						Content:  "service 会话挂起超限（无完成回执）——自动 respawn（同节点再发一次 spawn，#413 第 3 项）"})
				}
				spawnQ = append(spawnQ, spawnReq{kind: spawnKindService, run: *run, node: node, retry: true})
				continue
			}
			run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeServiceTimeout, At: stampNano(time.Now()), Note: "service 会话无回执：句柄关闭/超时（重试后仍无回执或节点已失配）——失败终态，缺口可见", Evidence: ev})
			// #353 节点终态判定结论入稿：service 超时终态判定结论随 run 可复盘。
			landNodeVerdict(run, run.PhaseNodeOf(node.Name), "service-timeout", "service 会话无回执：句柄关闭/超时（重试后仍无回执或节点已失配）——失败终态 | "+ev)
			r.emitServiceCheckpoint(*run) // #363 终态亦留草稿（后续同 issue 重开可续跑）
			run.Status = RunFailed
			run.SuspendWhy = ""
			if r.opts.Store != nil {
				persistAppend("run service 超时终态", r.opts.Store.AppendRun(runToRow(*run)))
			}
			r.notifyParentLocked(run) // 子 run 失败终态→父 join（fanout #6——不永久卡父 run）
			r.serviceTimedOut++
			continue
		}
		// agent-cli 挂起超时闸（issue #324——OpenAICLISessionCompleted 纯被动续行，CLI 会话
		// 异常终止/登录等待卡死不发完成信号；#79/#299 同范式不空等）：SuspendWhy=agent-cli
		// 挂起超阈值（缺省 20min——RunOptions.AgentCLISuspendTimeout 可配，<=0 走缺省）→
		// 先自动重试一次（同节点再派发启动——新 CLI 会话，History 落 agentcli-retry 锚重新
		// 计时）→ 再挂则失败终态（agentcli-timeout 行，Note=会话无回执原因；父 join 按失败
		// 如实计——notifyParentLocked）。登录等待超时由桥侧显式
		// 经 AgentCLILoginTimeout 收口（原因更精确——「等待 openai 登录超时」），本闸兜底
		// 其余无回执路径。OpenAICLISpawns 缺席=零翻转既有行为面（nil 闸不作用）。
		waitingForCLI := run.Status == RunSuspended && run.SuspendWhy == SuspendAgentCLI
		proxyFailure := waitingForCLI && agentCLIProxyRetryDue(run, time.Now())
		if waitingForCLI && (proxyFailure || agentCLISuspendedTooLong(run.History, r.agentCLITimeoutOf())) {
			node, ok := agentCLINodeOf(run.Nodes, run.Phase)
			if ok && agentCLIRetryCount(run.History) < agentCLIMaxRetries {
				at := stampNano(time.Now())
				note := "openai CLI 会话挂起超限（无完成回执）——旧死会话投影 stale 收口，自动重试一次（新会话，缺口可见）"
				if proxyFailure {
					note = "模型代理临时失败，回执确认未执行命令，等待 30 秒后重试当前节点"
				}
				run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeAgentCLIRetry, At: at, Note: note})
				if r.opts.Store != nil {
					persistAppend("run agent-cli 超时重试", r.opts.Store.AppendRun(runToRow(*run)))
				}
				spawnQ = append(spawnQ, spawnReq{kind: spawnKindAgentCLI, run: *run, node: node, retry: true})
				continue
			}
			reason := "openai CLI 会话无回执：CLI 退出未发布完成信号/超时（重试后仍无回执或节点已失配）——失败终态，缺口可见"
			edge := EdgeAgentCLITimeout
			if proxyFailure {
				reason, edge = "模型代理临时故障，自动重试次数已用完", EdgeAgentCLIError
			}
			run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: edge, At: stampNano(time.Now()), Note: reason})
			landNodeVerdict(run, run.PhaseNodeOf(node.Name), edge, reason)
			run.Status = RunFailed
			run.SuspendWhy = ""
			if r.opts.Store != nil {
				persistAppend("run agent-cli 超时终态", r.opts.Store.AppendRun(runToRow(*run)))
			}
			r.notifyParentLocked(run) // 子 run 失败终态→父 join（fanout #6——不永久卡父 run）
			continue
		}
		// 父 join 子流程预算闸（#259——run 1181 实证）：父 run 挂 fanout 等 join 时，任一子 run
		// 自首个重试行起持续挂起 >20min（与 service 挂死阈值同源）→ 父 run 直接 failed +
		// Escalate，不再被动等下一条 35m/51m 升级通知。判定先入队，主循环跑完再复核落终态
		// （同一拍内子 run 自己的超时闸可能刚好收口——先让子流程终态，父 join 自然续行，
		// 避免父先失败把同轮可收敛的批次误杀）。非 fanout 挂起/非父流程=零作用。
		if run.ParentRun == 0 && run.Status == RunSuspended && run.SuspendWhy == SuspendFanout {
			if _, _, overdue := r.fanoutChildRetryOverdueLocked(run); overdue {
				budgetQ = append(budgetQ, i)
				continue
			}
		}
		if len(run.Phases) == 0 || run.Status != RunRunning {
			continue // 相位未投影（未声明 phases 的 object 源）/ 非进行中（triggered/suspended/failed）=零动作
		}
		// H3 finish-tick 收口：上轮升级标记「本轮跑完再停」的 running run，本轮入口先暂停
		// （Paused 侧轨态），后续轮被 Status!=RunRunning 拦住—— Resume 才续行。
		if note := r.consumePendingEscalate(run); note != nil {
			escQ = append(escQ, *note)
			if r.opts.Store != nil {
				persistAppend("run finish-tick 暂停", r.opts.Store.AppendRun(runToRow(*run)))
			}
			continue
		}
		// H2 退避门：Verifying run 处于 onFailed 退避窗口内 → 本轮不重审（到期下轮自动再入，
		// level-triggered 不丢轮）。零声明/未退避=旧路径零翻转。
		if Phase(run.Phase) == Verifying && run.Retry.BackoffUntil(time.Now()) {
			continue
		}
		if r.opts.Brakes.Enabled && run.Brakes.MaxMutationsTick > 0 && mutated[run.Workflow] >= run.Brakes.MaxMutationsTick {
			r.capped++ // 超限本轮零动作（下轮续推——level-triggered 不丢轮）
			continue
		}
		// fanout 停留门（2026-11-28 E2E 实际缺口——arrival 绕过 landAfter 的补 landing）：
		// 派发节点经审批边/判断边到达（ResumeSignal/判断词查表不走 landAfterAdvanceLocked）时，
		// run 驻留在派发相位而落点判定只在 advance 步命中——下一轮 advance 直接把派发节点
		// 机械跳过（run138 Planning→Executing 实证）。本门=驻留即补 landing（innerGate 同款
		// 停留门语义）：当前相位=unit=workflow ∧ fanout 节点 ∧ History 无本相位 fanout-spawn
		// 行（未落过）→ 挂起+锁外派发（挂起 run 后续轮不再进入本分支——挂起面零动作）。
		// 父/子流程同相位词分域（run140 实际教训）：子 run 驻留同相位是子流程自己的节点语义
		// （doc-apply 写入续行）——派发机械是父流程专属，停留门只作用 ParentRun==0。
		if run.ParentRun == 0 {
			if node, ok := nodeOfPhase(run.Nodes, run.Phase); ok && r.subRunNode(node) {
				landed := false
				for _, h := range run.History {
					if h.On == EdgeFanoutSpawn && h.To == run.Phase {
						landed = true
						break
					}
				}
				if !landed {
					at := stampNano(time.Now())
					run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeFanoutSpawn, At: at})
					if node.Fanout == nil {
						run.History[len(run.History)-1].Note = "nested:" + node.Workflow
					}
					run.Status = RunSuspended
					run.SuspendWhy = SuspendFanout
					if node.Fanout != nil {
						run.FanoutPlan = node.Fanout.From
					}
					if r.opts.Store != nil {
						persistAppend("run 派发/引用驻留挂起", r.opts.Store.AppendRun(runToRow(*run)))
					}
					spawnQ = append(spawnQ, spawnReq{kind: subRunKind(node), run: *run, node: node})
					continue // 本轮止于嵌套 run 挂起（join 判据在 FanoutSignal）
				}
			}
		}
		// inner 停留门前置（2026-11-28 E2E 实际缺口二——收敛判定先于执行门）：原序 advance
		// 查表 miss（序列尾）→ converge 先落，inner 停留门排在 miss 之后=尾相位 inner 节点
		// 永不执行（run139 merge-results@Reporting 静默收束实证——rv12 起 merge 判定恰在
		// 尾相位：merge 完成才谈收束）。本门提至收敛判定前=真停留门语义：尾相位 inner 节点
		// 未执行 → 挂起+派发；执行完（History 有 inner-spawn）门放行 → miss 照旧收敛。
		// 中链 inner 节点行为不变（门命中时本就先于 advance 落挂起）。
		if isp := r.innerGateLocked(run); isp != nil {
			spawnQ = append(spawnQ, *isp) // executor=inner 轻量执行单元：当前相位停留执行——挂起+锁外派发
			continue
		}
		// service 停留门（与 fanout/inner 停留门同族——#330 根因收口）：service 节点经审批边
		// （ApprovalGranted：judge 自判放行/人批）或判断词到达时驻留本相位而不经
		// landAfterAdvanceLocked——下一轮 advance 会把 developer-system 机械跳过（run 28425
		// Executing 30s 空翻 Verifying、零 commit 实证）。驻留未落点=挂起+补派发。
		if sp := r.serviceGateLocked(run); sp != nil {
			spawnQ = append(spawnQ, *sp) // unit=service 执行单元：当前相位停留补 landing——挂起+锁外派发
			continue
		}
		// agent-cli 停留门（与 fanout/inner/service 停留门同族——#330 病灶形，issue #324）：
		// openai CLI agent 节点经审批边/判断词到达时驻留本相位而不经 landAfterAdvanceLocked
		// ——下一轮 advance 会把节点机械跳过。驻留未落点=挂起+补派发。
		if sp := r.agentCLIGateLocked(run); sp != nil {
			spawnQ = append(spawnQ, *sp) // provider=openai-cli 执行单元：当前相位停留补 landing——挂起+锁外派发
			continue
		}
		next, ok := stepByTable(run.Transitions, run.Phase, EdgeAdvance)
		if !ok {
			// F-04 正向末步收束（2026-11-26，workflow.md §1：Reporting 完成即 converged，
			// 绝不从 Reporting 经 advance 自动落 Failed）：序列尾（无 advance 行命中）且仍在
			// running 的 run 落 converged——phase 停驻正向末步原样，history 落收束行（零迁移
			// 计数——收束是状态词翻转非相位迁移，不占刹车变更额）。
			if Phase(run.Phase) != AwaitingApproval && (run.Phase != string(Failed)) {
				// #222 交付证据闸：父流程停在 repo-push 节点相位却无成功回执=push 责任真空
				// （会话只 commit 不 push、节点静默 no-op）——不落 converged，显式失败
				// [delivery-gap]，run 卡可见；默认跳过发版的批次（未到该相位）零翻转。
				if gap, note := deliveryGapLocked(run); gap {
					run.Status = RunFailed
					if run.DeliveryStatus == "" {
						run.DeliveryStatus = DeliveryNone
					}
					run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: "delivery-gap", At: stampNano(time.Now()), Note: note})
					if r.opts.Store != nil {
						persistAppend("run 交付缺口", r.opts.Store.AppendRun(runToRow(*run)))
					}
					r.notifyParentLocked(run)
					continue
				}
				// #330 判据②：bug 类修复子流程收束时零关联 commit →
				// 显式 failed + [zero-commit-gap]（缺口形态随子流程终态上行父 join 可见）。
				// 与 #222 delivery-gap 同闸形同收敛点（先交付后 commit 佐证）。
				if gap, note := zeroCommitGapLocked(run); gap {
					run.Status = RunFailed
					run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: "zero-commit-gap", At: stampNano(time.Now()), Note: note})
					if r.opts.Store != nil {
						persistAppend("run 零 commit 缺口", r.opts.Store.AppendRun(runToRow(*run)))
					}
					r.notifyParentLocked(run)
					continue
				}
				run.Status = RunConverged
				if run.DeliveryStatus == "" && run.ParentRun == 0 && len(run.SubRuns) > 0 {
					// 无交付证据的父流程收束：（defer-only 批次=无 commit 可推）。
					// repo-push 成功路径已由桥侧 SetDeliveryStatus 写穿透——此处只补诚实缺省；
					// 旧代 run（桥未写状态）有本相位成功回执=按已交付投影。
					run.DeliveryStatus = DeliveryNone
					for _, h := range run.History {
						if h.On == EdgeOpsResume && h.To == run.Phase {
							run.DeliveryStatus = DeliveryPushed
							break
						}
					}
				}
				run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: "converged", At: stampNano(time.Now())})
				if ref := r.bugDocInvalidateLocked(run); ref != "" {
					bugQ = append(bugQ, bugDocNote{run: *run, ref: ref})
				}
				if r.opts.Store != nil {
					persistAppend("run 收束", r.opts.Store.AppendRun(runToRow(*run)))
				}
				r.notifyParentLocked(run) // 子 run 终态→父 run join（fanout #6）
			}
			continue
		}
		if r.opts.VerifyGate != nil && Phase(run.Phase) == Verifying {
			// Verify 硬 gate 候选：离开 Verifying 相位先过审（审核锁外——不持 run 锁）。
			cands = append(cands, gateCand{run: *run})
			continue
		}
		if sp := r.landAfterAdvanceLocked(run, next); sp != nil {
			spawnQ = append(spawnQ, *sp) // service 执行单元落点：挂起+启动请求（出锁派发）
		}
		mutated[run.Workflow]++
		advanced++
		touched = append(touched, i)
	}
	// fanout join 补扫（2026-12-05 实证缺口）：FanoutSignal 是一次性信号——子 run 终态回执
	// 若在父 run SubRuns 回填窗口外丢失（早终态竞态/环挤出/重启恢复），父 run 永久挂
	// SuspendFanout（run 25704 实证：全部子 run converged 而父无 fanout-complete 行）。
	// 本补扫=每轮对 fanout 挂起的父 run 用环内子 run 当前复核 join 判据：全终态→同轮
	// fanout-complete 续行（与 fanoutSignalLocked 尾部同一判定单点，不发明新语义）。
	for i := range r.ring {
		run := &r.ring[i]
		if run.Status != RunSuspended || run.SuspendWhy != SuspendFanout {
			continue
		}
		// #294-1 item1 零子记录 join 超时闸：fanout-spawn 已落而子 run 行/SubRuns 零入库
		// （派发 goroutine 丢失/静默 panic——run 26751-26780 世代 21 run 卡 53min 实证，
		// 旧补扫对 len(SubRuns)==0 零作用）。超阈值=父 run 失败终态收口 + Escalate，
		// （升级挂起路径 NestedSpawnBlocked 的 run 已翻 escalate 形态不进本闸）。
		if len(run.SubRuns) == 0 {
			if waited, overdue := fanoutZeroSubJoinOverdueLocked(run); overdue {
				reason := "父 run fanout join 零子记录超限：fanout-spawn 后 " + waited.Round(time.Second).String() +
					" 无任何子 run 入库/升级留痕（阈值 " + fanoutSpawnJoinTimeout.String() + "）——" +
					"父 run 失败终态收口 + Escalate（#294-1，派发面静默丢失兜底）"
				histAppend(run, run.Phase, run.Phase, EdgeFanoutBudget)
				run.History[len(run.History)-1].Note = reason
				run.Status = RunFailed
				run.SuspendWhy = ""
				if r.opts.Store != nil {
					persistAppend("run 派发零子记录 join 超时终态", r.opts.Store.AppendRun(runToRow(*run)))
				}
				r.fanoutZeroJoinTimedOut++
				escQ = append(escQ, escalateNote{run: *run, reason: reason,
					target: run.OnFailed.EscalateTarget(), notify: run.OnEscalate.Notify})
				touched = append(touched, i)
			}
			continue
		}
		if diagFanoutJoin {
			log.Printf("workflow: fanout join 补扫扫描 fanout 挂起父 run=%d phase=%s subRuns=%+v", run.Run, run.Phase, run.SubRuns)
		}
		if r.fanoutJoinBackstopLocked(run) {
			if r.opts.Store != nil {
				persistAppend("run 派发汇聚（补扫）", r.opts.Store.AppendRun(runToRow(*run)))
			}
			touched = append(touched, i)
			advanced++
		}
	}
	// #259 父 join 子流程预算复核：主循环内的子 run 超时闸/回执可能已在本轮收口——只有仍处
	// fanout 挂起且子 run 仍在重试态的父 run 才落失败终态（同轮可收敛的批次不误杀）。
	for _, idx := range budgetQ {
		if idx < 0 || idx >= len(r.ring) {
			continue
		}
		run := &r.ring[idx]
		if run.Status != RunSuspended || run.SuspendWhy != SuspendFanout {
			continue
		}
		child, waited, overdue := r.fanoutChildRetryOverdueLocked(run)
		if !overdue {
			continue
		}
		reason := "父 run join 子流程预算超限：子 run " + fmt.Sprint(child.Run) +
			" 自首个重试行起已挂起 " + waited.Round(time.Second).String() +
			"（阈值 " + childRetryJoinBudget.String() + "）——父 run 失败终态 + Escalate（#259）"
		histAppend(run, run.Phase, run.Phase, EdgeFanoutBudget)
		run.History[len(run.History)-1].Note = reason
		run.Status = RunFailed
		run.SuspendWhy = ""
		if r.opts.Store != nil {
			persistAppend("run join 子流程预算终态", r.opts.Store.AppendRun(runToRow(*run)))
		}
		escQ = append(escQ, escalateNote{run: *run, reason: reason,
			target: run.OnFailed.EscalateTarget(), notify: run.OnEscalate.Notify})
		r.notifyParentLocked(run)
		touched = append(touched, idx)
	}
	// 写穿透（R-ENG §1）：本轮即时迁移过的 run 逐条 upsert（锁内同步与投影同序；失败只注记）。
	if r.opts.Store != nil {
		for _, i := range touched {
			persistAppend("run 推进", r.opts.Store.AppendRun(runToRow(r.ring[i])))
		}
	}
	r.advances += int64(advanced)
	r.circuitSweepLocked(&cbQ)                 // 熔断扫描（RunFailed/RunConverged 迁移捕捉——T-ENG-01 §9f）
	r.grantOutcomeSweepLocked(&escQ, &touched) // 授权记忆结局账回写（issue #293——grant 放行 run 终态回写，连败失效+Escalate）
	r.runBatchSweepLocked(&rbQ)                // 每 10 条终态批量扫描（runbatch.go——circuitSweepLocked 同点、同锁）
	r.collectApprovalNeededLocked(&needQ)
	r.mu.Unlock()
	// 每 10 条 run 终态批量上报（锁外——OnRunBatch 装配层发布 RunBatchDone，不阻塞订阅主干）。
	if r.opts.OnRunBatch != nil {
		for _, n := range rbQ {
			r.opts.OnRunBatch(n.TerminalCount, n.LastRun)
		}
	}
	// 熔断进入/复断上报（锁外——OnCircuitBroken 装配层发布 Escalate，同代次一次）。
	if r.opts.OnCircuitBroken != nil {
		for _, n := range cbQ {
			r.opts.OnCircuitBroken(n)
		}
	}
	// BugDoc 收尾标记失效（锁外——OnBugDocInvalidate 装配层落 label，不阻塞订阅主干）。
	if r.opts.OnBugDocInvalidate != nil {
		for _, n := range bugQ {
			r.opts.OnBugDocInvalidate(n.run, n.ref)
		}
	}
	// 僵尸 run NeedsHuman 上报（锁外走既有事件发布链——不持 run 锁，与 Verify 上报同款）。
	if r.opts.OnStaleNeedHuman != nil {
		for _, d := range staleHuman {
			r.opts.OnStaleNeedHuman(d)
		}
	}
	// #337 死会话探活伴随上报（锁外、且严格先于下方 spawnQ 重试派发执行：确保死会话的
	// transcript/宿主日志在 RetireStaleServiceSpawn 与新会话覆盖同路径日志前完成写入；
	// 终态无重试时写入后顺带收口旧 spawned 投影为 stale，不残留假在途行）。
	for _, dp := range deadProbeQ {
		if r.opts.OnServiceDeadProbe != nil {
			func() {
				defer func() { _ = recover() }()
				r.opts.OnServiceDeadProbe(dp.run, dp.node, dp.outcome, dp.elapsed)
			}()
		}
		if dp.retireOnly && r.opts.ServiceSpawns != nil {
			if retirer, ok := r.opts.ServiceSpawns.(ServiceSpawnRetirer); ok {
				retirer.RetireStaleServiceSpawn(dp.run.Run, dp.node.Name)
			}
		}
	}
	// service 启动派发（锁外——ServiceSpawner 非阻塞契约：投影在 SpawnFromRun 内自锁落环）；
	// 判决文档生成派发（锁外异步——DiffSummarizer 实现侧自管幂等，引擎不等待不重试）。
	for _, sp := range spawnQ {
		r.dispatchSpawnReq(sp)
	}

	// 阶段②：锁外审核（checker 真实执行——audit 只读幂等；每轮重审=修复后下轮即过）。
	type verdictCand struct {
		run RunRecord
		v   VerifyVerdict
	}
	var verdicts []verdictCand
	if len(cands) > 0 {
		for _, c := range cands {
			verdicts = append(verdicts, verdictCand{run: c.run, v: r.opts.VerifyGate.Verify(c.run)})
		}
	}

	// 阶段③：锁内复验落迁移（同 run∧同相位∧同状态才落——阶段②窗口内被审批信号/受理
	// 改写过的候选放弃本轮，下轮重审重判）+判定留痕；blocked 计数与回调清单出锁后上报。
	var blocked []verdictCand
	gatedPassed := 0
	retried := 0           // #39 本轮 retry-develop 回退数（计入推进返回——回退是一次真实迁移）
	var spawnQ3 []spawnReq // 阶段③ service 落点启动请求（出锁后派发——与阶段①同一契约）
	if len(verdicts) > 0 {
		r.mu.Lock()
		for _, vc := range verdicts {
			idx := r.indexOfRunLocked(vc.run.Run)
			if idx < 0 || r.ring[idx].Phase != vc.run.Phase || r.ring[idx].Status != vc.run.Status {
				continue // 竞态放弃本轮（run 已被改写——诚实投影不覆盖他轮迁移）
			}
			run := &r.ring[idx]
			run.Verify = &vc.v // 判定随 run 留痕（放行/卡两形态都留——证据面）
			if !vc.v.OK {
				r.gated++ // 卡 Verify：默认相位/状态原样保留（硬 gate 不放行）
				if r.opts.Store != nil {
					persistAppend("run 卡 Verify 判定", r.opts.Store.AppendRun(runToRow(*run)))
				}
				blocked = append(blocked, vc)
				// #39/#42 + H2/H3：onFail=retry-develop 回退 / onFailed 退避升级 / 回滚四类分派。
				// 零声明的 builtin/旧对象 = 既有原样保留（handleVerifyFailureLocked 只走退避/升级
				// 当声明存在——MaxAttempts=0 且 backoff 空时仅留轨迹，不改相位/状态）。
				if r.handleVerifyFailureLocked(run, vc.v, &spawnQ3, &escQ) {
					retried++
				}
				continue
			}
			// 放行：清退避/失败计数（一次通过=新一轮，后续失败从 0 计）。
			run.Retry.FailureAttempts = 0
			run.Retry.RetryAfter = ""
			if r.opts.Brakes.Enabled && run.Brakes.MaxMutationsTick > 0 && mutated[run.Workflow] >= run.Brakes.MaxMutationsTick {
				r.capped++ // 刹车超限：放行判定留痕、迁移让下轮（level-triggered 不丢轮）
				continue
			}
			next, ok := stepByTable(run.Transitions, run.Phase, EdgeAdvance)
			if !ok {
				continue // 防御：表行在阶段②窗口被改写致 advance 行缺席——零动作
			}
			if sp := r.landAfterAdvanceLocked(run, next); sp != nil {
				spawnQ3 = append(spawnQ3, *sp) // gate 放行落点又是 service 节点（Verifying→Deploying 链）——出锁派发
			}
			mutated[run.Workflow]++
			gatedPassed++
			if r.opts.Store != nil {
				persistAppend("run Verify 放行", r.opts.Store.AppendRun(runToRow(*run)))
			}
		}
		r.advances += int64(gatedPassed)
		r.collectApprovalNeededLocked(&needQ)
		r.mu.Unlock()
	}
	// 阶段③ service 启动派发（锁外——与阶段①同一非阻塞契约）。
	for _, sp := range spawnQ3 {
		r.dispatchSpawnReq(sp)
	}
	// 锁外上报（Escalate 发布不持锁——回调侧可走总线/HTTP 面任意时长）。
	if r.opts.OnVerifyBlocked != nil {
		for _, vc := range blocked {
			r.opts.OnVerifyBlocked(vc.run, vc.v)
		}
	}
	// #39/#42 升级/回滚上报（OnEscalate 钩子——装配层发 Escalate 事件 root+bind-role 双通道）。
	// #294-2 item2：blocked 原因持久账去重——窗口内同 (involved, 形态) 重复升级收敛为一条
	//（run 级留痕已随终态/轨迹入库，只跳过重复事件；首条放行并记账，账经 Store 持久跨重启）。
	if r.opts.OnEscalate != nil {
		for _, n := range escQ {
			if !r.escalateAllowed(n.run.Involved, n.reason, time.Now()) {
				continue
			}
			r.opts.OnEscalate(n.run, n.reason, n.target, n.notify)
		}
	}
	// #168 闸锚挂起人注意事件（锁外同轮上报；未挂钩子=零翻转）。
	r.notifyApprovalNeeded(needQ)
	return advanced + gatedPassed + retried
}

// applyAdvanceLocked 单步迁移落环（调用方持 r.mu——阶段①/③共用同一落点语义：落闸锚挂起/
// 落侧轨终点锚 Failed 终态；其余相位 running 续行）。
// F-04（2026-11-26 状态机纠偏）：正向序列止于 Reporting（声明面已摘除线性尾 Failed）——
// 落正向末步本轮仍 running（迁移判定=相位步进）；收束=下一轮序列尾判定（Advance 序列尾
// 分支落 converged——一步一迁移口径不变，Reporting 完成即正常收束）。
func (r *RunLog) applyAdvanceLocked(run *RunRecord, next string) {
	at := stampNano(time.Now())
	run.History = append(run.History, HistoryRow{From: run.Phase, To: next, On: EdgeAdvance, At: at})
	run.Phase = next
	switch Phase(next) {
	case AwaitingApproval: // 落闸锚=挂起（迁移判定落点即判定——规则 13 第一层通用化）
		// T-SEC-01b：授权记忆放行先于挂起判定——remembered=已授权不挂起（轨迹行留痕）。
		if !r.gateAutoPass(run.ApprovalMode) {
			if r.grantRememberedLocked(run.Workflow, run.Type, run.ApprovalPolicy) {
				grantRememberHist(run, GrantActionFor(*run))
			} else {
				run.Status = RunSuspended
			}
		} else if len(run.History) > 0 {
			// #8 auto 档自动放行留痕：无人工介入点不挂起、不产生人工待批事件，
			// 但判定链路必须可追溯——落轨迹行（Actor=workflow:auto，理由=无草稿放行）。
			last := len(run.History) - 1
			run.History[last].Actor = "workflow:auto"
			run.History[last].Note = "无草稿放行（auto 档——无人工介入点，自动放行；判定理由=无待批稿）"
		}
	case Failed: // 落侧轨终点锚=终态（仅声明仍携带 Failed 形态的旧对象 spec 可达——非引擎失败语义）
		run.Status = RunFailed
		r.notifyParentLocked(run) // 子 run 失败终态同样唤醒父 join（#6）
	}
}

// spawnReq 落点派发请求（锁内收集、出锁派发——ServiceSpawner/DiffSummarizer 非阻塞契约
// 的中转形态）。kind 区分落点类型：service=启动执行单元；diffdoc=审批判决文档生成
// （2026-11-28 用户裁定 ops_core_inner_agent）。
const (
	spawnKindService       = "service"
	spawnKindDiffDoc       = "diffdoc"
	spawnKindInner         = "inner"
	spawnKindApprovalJudge = "approval-judge"
	spawnKindFanout        = "fanout"
	spawnKindNested        = "nested" // unit=workflow 内联引用（workflow:<name>，非 fanout）——单实例嵌套 run
	spawnKindOps           = "connectops"
	spawnKindPlan          = "plan-session" // 2026-11-29 workflow.md §9c：plan-design 节点重型 dsh session 启动
	spawnKindNodeExecute   = "nodeExecute"
	spawnKindAgentCLI      = "agent-cli" // issue #324：provider=openai-cli 的 agent 节点 openai CLI 会话启动
)

type spawnReq struct {
	kind    string        // service（缺省形态兼容）| diffdoc | inner
	run     RunRecord     // 派发时点 run 快照（含 Nodes/Target/Involved——启动/判决投影溯源面）
	node    NodeView      // 落点节点投影（unit=service；diffdoc 时零值）
	retry   bool          // #126/#127：超时重试启动——派发前先 retire 旧死会话投影/退避重派
	backoff time.Duration // #127：inner 无回执重派的指数退避等待（<=0=立即派发，零翻转）
}

// landAfterAdvanceLocked 单步迁移落点（含 service 执行单元挂起面——2026-11-27 service
// session 裁决；含审批判决文档触发面——2026-11-28 ops_core_inner_agent 裁决）：落点=service
// 节点且 ServiceSpawner 已挂接 → 挂起（suspendWhy=service）+ 迁移行 on=service-spawn +
// 返回启动请求；落点=人审闸锚且实际挂起（auto/agent 直续不触发）且 DiffSummarizer 已挂接
// → 返回判决文档生成请求；其余落点=applyAdvanceLocked 既有语义（返回 nil）。调用方持 r.mu。
// 两个能力面缺席（nil）=零翻转：既有行为面不变。
func (r *RunLog) landAfterAdvanceLocked(run *RunRecord, next string) *spawnReq {
	// 第四形态 unit=workflow（2026-11-28 #6 派发 / 2026-11-29 §1.4 内联引用）：落嵌套
	// run 节点即挂起（suspendWhy=fanout，两形态共用 join），锁外派发——fanout 经
	// FanoutLauncher 读计划派发 N 子 run，内联引用（workflow:<name>，无 fanout）引擎原生
	// 建单实例子 run；父 run join 等全部子 run 终态。
	if node, ok := nodeOfPhase(run.Nodes, next); ok && r.subRunNode(node) {
		at := stampNano(time.Now())
		run.History = append(run.History, HistoryRow{From: run.Phase, To: next, On: EdgeFanoutSpawn, At: at})
		if node.Fanout == nil {
			run.History[len(run.History)-1].Note = "nested:" + node.Workflow
		}
		run.Phase = next
		run.Status = RunSuspended
		run.SuspendWhy = SuspendFanout
		if node.Fanout != nil {
			run.FanoutPlan = node.Fanout.From
		}
		return &spawnReq{kind: subRunKind(node), run: *run, node: node}
	}
	if r.opts.PlanSessions != nil {
		if node, ok := planNodeOf(run.Nodes, next); ok {
			at := stampNano(time.Now())
			run.History = append(run.History, HistoryRow{From: run.Phase, To: next, On: EdgePlanSpawn, At: at})
			run.Phase = next
			run.Status = RunSuspended
			run.SuspendWhy = SuspendPlan
			return &spawnReq{kind: spawnKindPlan, run: *run, node: node}
		}
	}
	// #174 no-op 显式化：落 unit=service 节点而 ServiceSpawner 未挂接（CORE_SYSTEM_SERVICE_
	// SPAWN_ADDR 缺席）时不再静默纯查表推进（run 谎称 converged 不可信）——显式失败终态：
	// history 行 Note=缺口原因（「无作业通路」），父 join 按失败如实计。
	if _, ok := serviceNodeOf(run.Nodes, next); ok && r.opts.ServiceSpawns == nil {
		at := stampNano(time.Now())
		run.History = append(run.History, HistoryRow{From: run.Phase, To: next, On: EdgeServiceSpawn, At: at,
			Note: "service 执行单元无作业通路：ServiceSpawner 未挂接（runtime.spawnBridges.serviceSpawn 全缺席）——作业不执行，显式失败（#174；R-ENG-24 形态对齐）"})
		run.Phase = next
		run.Status = RunFailed
		run.SuspendWhy = ""
		r.notifyParentLocked(run) // 子 run 失败终态→父 join（fanout #6——不永久卡父 run）
		return nil
	}
	if r.opts.ServiceSpawns != nil {
		if node, ok := serviceNodeOf(run.Nodes, next); ok {
			at := stampNano(time.Now())
			run.History = append(run.History, HistoryRow{From: run.Phase, To: next, On: EdgeServiceSpawn, At: at})
			run.Phase = next
			run.Status = RunSuspended
			run.SuspendWhy = SuspendService
			return &spawnReq{kind: spawnKindService, run: *run, node: node}
		}
	}
	// connectops 执行单元实际执行（2026-11-28 用户裁定「做成workflow的一个节点。即gh-release
	// 包括git push/release[scheme调用]」——opsrun.go）：落 connectops 节点即挂起
	// （suspendWhy=connectops）+ 锁外派发 RunOp（实现侧按 node.Connector 查 ops 注册表
	// Invoke）；完成回执 OpsSignal 续行（on=connectops-resume / connectops-error）。
	if r.opts.ConnectOpsRunner != nil {
		if node, ok := opsNodeOf(run.Nodes, next); ok {
			at := stampNano(time.Now())
			run.History = append(run.History, HistoryRow{From: run.Phase, To: next, On: EdgeOpsRun, At: at,
				Evidence: opsAnchorEvidence(node)})
			run.Phase = next
			run.Status = RunSuspended
			run.SuspendWhy = SuspendOps
			return &spawnReq{kind: spawnKindOps, run: *run, node: node}
		}
	}
	// #228 交付类 op fail-closed：落 connectops 交付节点（issue-comment/issue-close/repo-push/
	// release-publish）而 ConnectOpsRunner 未挂接（CORE_SYSTEM_CONNECTOPS_RUN 缺席）时不再
	// 静默纯查表推进——旧「零翻转」口径对交付节点意味着「不做任何事也 converged」：run 显示
	// 成功、issue 面零痕迹（129 个 Feedback-converged run 零回帖实证）。显式失败终态 + history
	// 缺口注记，父 join 按失败如实计。
	if node, ok := opsNodeOf(run.Nodes, next); ok && IsDeliveryOp(node.Op) {
		at := stampNano(time.Now())
		run.History = append(run.History, HistoryRow{From: run.Phase, To: next, On: EdgeOpsRun, At: at,
			Note: opsNoPathNote(node.Op), Evidence: opsAnchorEvidence(node)})
		run.Phase = next
		run.Status = RunFailed
		run.SuspendWhy = ""
		r.notifyParentLocked(run) // 子 run 失败终态→父 join（fanout #6——不永久卡父 run）
		return nil
	}
	// nodeExecute 节点现场执行（node-execute.md v2——与 connectops 零复用的独立执行面）：
	// 落 unit=nodeExecute 节点即挂起（suspendWhy=nodeExecute）+ 锁外派发 RunNode；完成回执
	// NodeExecuteSignal 续行（on=nodeExecute-resume / error）。nil=零翻转。
	if node, ok := nodeExecuteNodeOf(run.Nodes, next); ok {
		at := stampNano(time.Now())
		if r.opts.NodeExecuteRunner != nil {
			run.History = append(run.History, HistoryRow{From: run.Phase, To: next, On: EdgeNodeExecuteRun, At: at})
			run.Phase = next
			run.Status = RunSuspended
			run.SuspendWhy = SuspendNodeExecute
			return &spawnReq{kind: spawnKindNodeExecute, run: *run, node: node}
		}
		if requiresNodeExecution(node) {
			run.History = append(run.History, HistoryRow{From: run.Phase, To: next, On: EdgeNodeExecuteError,
				At: at, Note: "NodeExecute 执行器未启用"})
			run.Phase = next
			run.Status = RunFailed
			run.SuspendWhy = ""
			r.notifyParentLocked(run)
			return nil
		}
	}
	// issue #324 openai CLI agent 执行单元：落 provider=openai-cli 的 unit=agent 节点即挂起
	// （suspendWhy=agent-cli）+ 迁移行 on=agentcli-spawn + 锁外派发 SpawnAgentCLI（实现侧
	// 桥按节点声明启动 openai CLI 子进程会话——登录检测/URL 透出/上下文注入都在桥侧）；完成
	// 回执 AgentCLISignal 续行（on=agentcli-resume，会话锚随行回填）。nil=零翻转（既有
	// agent 节点 DSH 通路零变化——provider 空/其它形态不命中本面）。
	if node, ok := agentCLINodeOf(run.Nodes, next); ok {
		at := stampNano(time.Now())
		if r.agentCLISpawner(node) != nil {
			run.History = append(run.History, HistoryRow{From: run.Phase, To: next, On: EdgeAgentCLISpawn, At: at})
			run.Phase = next
			run.Status = RunSuspended
			run.SuspendWhy = SuspendAgentCLI
			return &spawnReq{kind: spawnKindAgentCLI, run: *run, node: node}
		}
		if node.Connector != "" || node.PrerequisiteRef != "" {
			run.History = append(run.History, HistoryRow{From: run.Phase, To: next, On: EdgeAgentCLIError,
				At: at, Note: "ConnectorOps Agent 执行器未启用"})
			run.Phase = next
			run.Status = RunFailed
			run.SuspendWhy = ""
			r.notifyParentLocked(run)
			return nil
		}
	}
	if node, ok := nodeOfPhase(run.Nodes, next); ok && node.PrerequisiteRef != "" {
		failNodeWithoutPrerequisiteDispatch(run, next)
		r.notifyParentLocked(run)
		return nil
	}
	r.applyAdvanceLocked(run, next)
	// 审批判决触发窗口：本轮刚落人审/自审挂起（挂起 run 后续轮被 Status!=RunRunning 跳过，
	// 本函数是唯一命中点）。agent 模式挂 judge=实际判决决派发（ops_core_inner_agent 按
	// autoCriteria 判+DocumentDiff 留痕）；其余（human）=人审判决文档生成。
	if Phase(run.Phase) == AwaitingApproval && run.Status == RunSuspended {
		if r.selfApproveMode(run.ApprovalMode) {
			if sp := r.beginSelfApproveLocked(run); sp != nil {
				return sp
			}
		}
		if r.opts.DiffSummarizer != nil {
			return &spawnReq{kind: spawnKindDiffDoc, run: *run}
		}
	}
	return nil
}

func isAutoPassApproval(mode string) bool {
	return mode == "auto" // agent=实际判决决（judge 缺席时 gateAutoPass 保留旧形态零翻转）
}

// indexOfRunLocked 按 run 序号定位环内下标（-1=已被环挤出/不在册）。
func (r *RunLog) indexOfRunLocked(id int64) int {
	for i := range r.ring {
		if r.ring[i].Run == id {
			return i
		}
	}
	return -1
}

// EventAdvanceSink 事件驱动推进面（v0.29 事件驱动推进源首段——巡检轮与推进轮合一，
// workflow.md 规则 15 v0.29 段）——RunSink 的**可选能力接口**：实现侧声明承接「引擎内部源
// 事件落 run 同轮」的全量推进轮（与定时轮同一查表落点/同一落点语义——判定器零改动，只加
// 驱动源）。hub 按能力断言转发（类型断言失败=不转发——能力增量不破既有 sink 契约，
// ResumeSink 同款范式）；**挂接时机由装配层控制**（推进总闸 `--advance-interval` 开启才
// 挂接——事件驱动源不旁路总闸，关断语义组合声明面先定）；转发前提=该事件**落了 run** ∧
// `source ∈ beatSources`（引擎装配的内部源审计事实——event.md 规则 10/规则 12 服务侧
// 判定口径：v0.29 首段生产者=ReconcileTick source=core，v0.30 connector watch 桥接源
// ExternalChanged source=connector；metrics 阈值等其余引擎内部源随各自声明面顺延自动纳入）。
type EventAdvanceSink interface {
	Advance() int
}

// 编译期断言：RunLog 满足 EventAdvanceSink（事件轮面在位——v0.29）。
var _ EventAdvanceSink = (*RunLog)(nil)

// Advancer 装配层定时驱动器（v0.26 异步推进首段）——patrol.Ticker 同款装配范式：
// 生产者=装配层定时器（触发面非请求端点）；cored 装配层持有，每轮调推进入口。
// 缺省关断（interval=0 零推进）：缺省不改既有行为面，按部署显式开启。
type Advancer struct {
	runs     *RunLog
	interval time.Duration
}

// NewAdvancer 构建推进器。interval<=0=关断（Enabled=false，Run 即返）。
func NewAdvancer(runs *RunLog, interval time.Duration) *Advancer {
	return &Advancer{runs: runs, interval: interval}
}

// Enabled 推进器是否开启：interval>0 ∧ runs 已挂接（缺省 0=关断——缺省不改既有行为面）。
func (a *Advancer) Enabled() bool {
	return a != nil && a.interval > 0 && a.runs != nil
}

// Interval 推进间隔（stderr 装配锚报告用；未开启时返回零值）。
func (a *Advancer) Interval() time.Duration {
	if a == nil {
		return 0
	}
	return a.interval
}

// Run 推进主循环：每 interval 到点调用一次推进入口（ctx 取消即退场，幂等可重启）。
// 未开启（Enabled=false）即返——关断=零推进（机械判别器的关断面）。
func (a *Advancer) Run(ctx context.Context) {
	if !a.Enabled() {
		return
	}
	tk := time.NewTicker(a.interval)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			a.runs.Advance() // 查表纯判定无失败路径；零迁移轮=零动作
		}
	}
}

// dispatchSpawnReq 落点请求出锁分派（service=启动执行单元；diffdoc=审批判决文档生成——
// goroutine 异步，引擎不等待；实现侧幂等/防重复自管）。kind 空形态=既有 service 兼容。
func (r *RunLog) dispatchSpawnReq(sp spawnReq) {
	if sp.node.PrerequisiteRef != "" {
		if r.beginNodePrerequisites(sp) {
			go r.prepareNode(sp)
		}
		return
	}
	r.dispatchPreparedNode(sp)
}

func (r *RunLog) dispatchPreparedNode(sp spawnReq) {
	switch sp.kind {
	case spawnKindDiffDoc:
		if r.opts.DiffSummarizer == nil {
			return
		}
		go func(run RunRecord, objKey string) {
			// panic 屏蔽：判决文档是旁路面——引擎运行环零阻断（实现侧自行记日志）。
			defer func() { _ = recover() }()
			r.opts.DiffSummarizer.OnApprovalSuspended(run, objKey)
		}(sp.run, sp.run.Involved)
	case spawnKindApprovalJudge:
		r.dispatchApprovalJudge(sp)
	case spawnKindFanout:
		r.dispatchFanout(sp)
	case spawnKindNested:
		r.dispatchNested(sp)
	case spawnKindInner:
		if r.opts.InnerAgent == nil {
			return
		}
		// #127 容量闸：inner LLM 派发是进程级共享出口——复用 fanout 并发旋钮，超额在
		// goroutine 内排队（Acquire 不阻塞 Advance 运行环）。退避在占位前完成，不占闸等睡；
		// Release 覆盖 panic 与 error 早退路径（不泄漏并发位）。
		gate := InnerDispatchGate()
		// #294-5 item5：派发幂等键移交（重派带同 requestId）——键=起跑行 Evidence
		// （spawn/retry 同键）；实现侧实现 InnerRequestKeyed 时按键做在途去重/迟到回执
		// 丢弃，原会话迟到不再重复执行双计费。无键行（旧代 run）=空串零翻转。
		ikey := lastInnerDispatchKey(sp.run.History)
		if ikey == "" {
			ikey = InnerRequestID(sp.run, sp.node)
		}
		if keyed, okk := r.opts.InnerAgent.(InnerRequestKeyed); okk {
			keyed.SetInnerRequestKey(sp.run, sp.node, ikey)
		}
		go func(run RunRecord, node NodeView, backoff time.Duration, reqKey string) {
			defer func() { _ = recover() }() // panic 不崩引擎（实现侧 trace 自记）
			if backoff > 0 {
				time.Sleep(backoff)
			}
			gate.Acquire()
			defer gate.Release()
			decision, err := r.opts.InnerAgent.RunInner(run, node)
			if err != nil {
				// batch-judge-regression：失败不再静默——实现侧支持 InnerFailureReporter
				// 时回执 inner-fail 轨迹行（run 面原因可见）；run 仍保持挂起（既有形态，
				// 终态收敛归 inner-retry/inner-timeout 闸）。未实现=零翻转（原静默形）。
				if fr, okk := r.opts.InnerAgent.(InnerFailureReporter); okk {
					fr.InnerFailKeyed(run.Run, reqKey, node.Name, err.Error())
				}
				return // 失败=留挂起（run.status.lastError 由实现侧写；续行靠重试/人介入）
			}
			r.InnerDoneKeyed(run.Run, reqKey, "inner:"+node.Name, decision)
		}(sp.run, sp.node, sp.backoff, ikey)
	case spawnKindOps:
		if r.opts.ConnectOpsRunner == nil {
			return
		}
		go func(run RunRecord, node NodeView) {
			defer func() { _ = recover() }() // panic 不崩引擎（实现侧 trace 自记——回执失败态留挂起）
			r.opts.ConnectOpsRunner.RunOp(run, node)
		}(sp.run, sp.node)
	case spawnKindPlan:
		if r.opts.PlanSessions == nil {
			return
		}
		// 桥自身非阻塞（HTTP 异步）——与 service 默认分支同款同步调用，不下 goroutine。
		r.opts.PlanSessions.SpawnPlanSession(sp.run, sp.node)
	case spawnKindNodeExecute:
		if r.opts.NodeExecuteRunner == nil {
			return
		}
		go func(run RunRecord, node NodeView) {
			defer func() { _ = recover() }() // panic 不崩引擎（回执失败态留挂起）
			r.opts.NodeExecuteRunner.RunNode(run, node)
		}(sp.run, sp.node)
	case spawnKindAgentCLI:
		spawner := r.agentCLISpawner(sp.node)
		if spawner == nil {
			return
		}
		// issue #324：超时重试前先收口旧死会话投影（翻 stale 解单飞锁——service 同款
		// 防御），否则单飞幂等会吞掉新启动只留 retry 轨迹。
		if sp.retry {
			if retirer, ok := spawner.(AgentCLISpawnRetirer); ok {
				retirer.RetireStaleAgentCLISpawn(sp.run.Run, sp.node.Name)
			}
		}
		go func(run RunRecord, node NodeView) {
			defer func() { _ = recover() }() // panic 不崩引擎（桥侧 trace 自记——回执失败态留挂起）
			spawner.SpawnAgentCLI(run, node)
		}(sp.run, sp.node)
	default:
		if r.opts.ServiceSpawns != nil {
			// #126：超时重试启动前先收口旧死会话投影（翻 stale 解单飞锁），否则
			// ServiceSpawnLog.Dispatch 的同 run+node 单飞幂等会把新启动 dedup 掉，
			// 只留 service-retry 轨迹不重拉，父流程 fanout 永久悬挂。能力缺席=零翻转。
			if sp.retry {
				if retirer, ok := r.opts.ServiceSpawns.(ServiceSpawnRetirer); ok {
					retirer.RetireStaleServiceSpawn(sp.run.Run, sp.node.Name)
				}
			}
			r.opts.ServiceSpawns.SpawnFromRun(sp.run, sp.node)
		}
	}
}
