package workflow

import (
	"fmt"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// 所有可能读取文档的解析、池选和默认值合并都在锁外完成。
type startPlan struct {
	wf, source, entryPhase string
	phases                 []string
	trans                  []TransitionRow
	spec                   SpecView
	pool                   *startPool
	brakes                 BrakeView
	circuit                CircuitBreakerSpec
	manualOverride         bool
}

type startPool struct {
	node          NodeView
	agent, reason string
	ok            bool
}

func normalizeStartTime(rec *TriggerRecord) {
	// 受理时刻归一（issue #246）：TimerTick 调度源直投本入口（不经 Trigger 骨架），
	// TriggerRecord 未带 ReceivedAt → StartedAt/首步 history 落零值（9/1050 实证）。
	// 所有直投受理面共用本归一：有事件时刻退事件时刻，皆缺才取当前时刻——
	// 恒非零，挂死判定/耗时显示不再吃到 0001-01-01。
	if rec.ReceivedAt.IsZero() {
		if !rec.At.IsZero() {
			rec.ReceivedAt = rec.At
		} else {
			rec.ReceivedAt = time.Now().UTC()
		}
	}
}

func (r *RunLog) startAnchor(rec TriggerRecord) (*startPlan, bool) {
	wf, source, phases, trans := resolveRunAnchor(rec.Route)
	// #451 default-task v2 chat 直达：触发源=ChatTaskSubmitted 且目标=default-task 时落
	// chat-direct 相位序列（无审批闸——免的是人工放行不是纪律，安全兜底=brakes+写面闸+
	// maxRiskLevel；default-task-design.md §5.2）。表行取 chatDirectSpec 物化（含 entry:
	// ChatTaskSubmitted 入口边）；经典 TaskStateChanged/ProposalApproved 入口零翻转。
	if rec.Type == ChatTaskEvent && wf == "default-task" {
		cs := chatDirectSpec()
		wf, source, phases, trans = cs.Name, SpecBuiltin, phaseNames(cs.Phases), transitionRows(cs.Transitions)
	}
	// 派发别名消解（issue #54）：对账锚 owner-workflow → core-workflow，scheme 别名表若把
	// core-workflow 指向 core-system-developer-loop（runtime.workflows.default 同词），按目标名
	// 重新解析——按声明匹配 入口边与 enabled 判定锚均落到 developer-loop 本体。判定在锁外
	// （别名闭包读 scheme 不持 r.mu），缺席/自映射=既有行为面零翻转。
	if route := r.resolveStartRoute(rec.Route); route != rec.Route {
		wf, source, phases, trans = resolveRunAnchor(route)
	}
	guide := rec.Type == ProjectGuideEvent && rec.Source == "manual" && wf == "simple-shot"
	if guide {
		spec := builtinSpec(wf, []Phase{Idle, Analyzing, AwaitingApproval, Executing, Reporting})
		phases, trans = phaseNames(spec.Phases), transitionRows(spec.Transitions)
	}
	return &startPlan{wf: wf, source: source, phases: phases, trans: trans}, guide
}

func (r *RunLog) resolveStartPlan(rec TriggerRecord) (*startPlan, string) {
	p, guide := r.startAnchor(rec)
	wf := p.wf
	if r.opts.Installed != nil && !r.opts.Installed(wf, rec.ParentRun > 0) && !guide {
		r.mu.Lock()
		r.disabled++
		r.mu.Unlock()

		return nil, "workflow-not-installed"
	}
	if rec.RunRequest != nil && (r.opts.Specs == nil || r.opts.ReviewedSpec == nil || rec.RunRequest.WorkflowRef != "Workflow/"+rec.ReplayWorkflowScope+"/"+wf) {
		return nil, "一次性任务无法核对工作流版本"
	}
	if r.opts.Specs != nil {
		if reason := r.applyStartSpec(p, rec); reason != "" {
			return nil, reason
		}
	}
	if r.opts.SystemGuard != nil {
		if reason := r.opts.SystemGuard(rec, p.spec, p.wf); reason != "" {
			return nil, reason
		}
	}
	if rec.ChangeSystem != "" {
		if rec.ChangeApproval == "agent" && !containsPhase(p.phases, string(AwaitingApproval)) {
			return nil, "agent-approval-gate-missing"
		}
		if p.spec.Approval.Mode == schemelib.ApprovalModeHuman {
			p.spec.ApprovalMode = schemelib.ApprovalModeHuman
		} else if p.spec.ApprovalMode == "" || p.spec.ApprovalMode == schemelib.ApprovalModeAuto && rec.ChangeApproval == "agent" {
			p.spec.ApprovalMode = rec.ChangeApproval
			p.spec.Approval.Mode = rec.ChangeApproval
		}
		if rec.ChangeRisk != "" && (p.spec.Approval.MaxRiskLevel == "" || rec.ChangeRisk == "low" || p.spec.Approval.MaxRiskLevel == "high") {
			p.spec.Approval.MaxRiskLevel = rec.ChangeRisk
		}
	}
	p.pool = r.selectStartPool(p.spec.Nodes)
	r.applyStartApprovalDefaults(&p.spec)
	p.brakes = effectiveBrakes(r.opts.Brakes.Resolver, wf)
	p.circuit = effectiveCircuitBreaker(r.opts.CircuitBreaker.Resolver, wf)
	if !r.allowStartRule(p, rec.Source == "manual") {
		r.mu.Lock()
		r.disabled++
		r.mu.Unlock()
		return nil, StartReasonDisabled
	}
	return p, ""
}

func (r *RunLog) applyStartSpec(p *startPlan, rec TriggerRecord) string {
	var view SpecView
	inputs := rec.PlanInputs
	if rec.Delivery != nil {
		inputs = &rec.Delivery.Bindings
	}
	if inputs != nil && inputs.StageScheme != "" {
		if rec.ChangeStage == "" || rec.ChangeSystem == "" || r.opts.ReviewedStageSpec == nil {
			return "缺少已审核的系统阶段"
		}
		view = r.opts.ReviewedStageSpec(rec.ReplayWorkflowScope, p.wf, rec.ChangeSystem, rec.ChangeStage, inputs)
	} else if (inputs != nil || (rec.QueueFork || rec.RunRequest != nil || rec.ChangeStage != "") && rec.ReplayWorkflowScope != "") && r.opts.ReviewedSpec != nil {
		view = r.opts.ReviewedSpec(rec.ReplayWorkflowScope, p.wf)
	} else {
		view = r.opts.Specs.ResolveSpec(p.wf)
	}
	if inputs != nil && inputs.WorkflowDigest != ExecutionSpecDigest(view) {
		return "交付计划工作流输入发生变化，请重新预览"
	}
	if view.BindingError != "" {
		return view.BindingError
	}
	if rec.ReplayWorkflowScope != "" && rec.ReplayWorkflowScope != view.Scope {
		return "workflow-scope-changed"
	}
	if req := rec.RunRequest; req != nil {
		if req.WorkflowRevision < 1 || req.WorkflowRevision != view.WorkflowRevision {
			return "工作流版本已变化，请重新预览"
		}
		if !acceptsRequest(view) {
			return "一次性任务需要能读取 trigger 的执行节点"
		}
	}
	p.spec = view
	// Keep the guide and chat-specific entry sequences for their special events.
	special := p.wf == "simple-shot" && rec.Type == ProjectGuideEvent && rec.Source == "manual" || p.wf == "default-task" && rec.Type == ChatTaskEvent
	if IsBuiltin(p.wf) && !special && view.MutableTopology &&
		len(view.Phases) > 0 && len(view.Transitions) > 0 {
		p.source = SpecObject
	}
	if p.source == SpecObject {
		if len(view.Transitions) > 0 {
			p.trans = view.Transitions
		}
		if len(view.Phases) > 0 {
			p.phases = view.Phases
		}
	}
	if phase, filtered := view.documentEntry(rec); filtered {
		if phase == "" || !containsPhase(p.phases, phase) {
			r.mu.Lock()
			r.entryFiltered++
			r.mu.Unlock()
			return StartReasonEntryFiltered
		}
		p.entryPhase = phase
	}
	return ""
}

// 首个声明池的 Agent 节点决定本次运行的执行者，保留选择失败的原因。
func (r *RunLog) selectStartPool(nodes []NodeView) *startPool {
	if r.opts.PoolAgent == nil {
		return nil
	}
	for _, n := range nodes {
		if n.Unit == schemelib.NodeUnitAgent && strings.TrimSpace(n.Pool) != "" {
			agent, reason, ok := r.opts.PoolAgent.Select(n.Pool, n.Selector)
			return &startPool{node: n, agent: agent, reason: reason, ok: ok}
		}
	}
	return nil
}

func (r *RunLog) applyStartApprovalDefaults(spec *SpecView) {
	if r.opts.ApprovalDefaults == nil {
		return
	}
	defaults := r.opts.ApprovalDefaults()
	if spec.ApprovalMode == "" {
		spec.ApprovalMode = defaults.Mode
		spec.Approval.Mode = defaults.Mode
	}
	if spec.Approval.AutoCriteria == "" {
		spec.Approval.AutoCriteria = defaults.AutoCriteria
	}
	if spec.Approval.MaxRiskLevel == "" {
		spec.Approval.MaxRiskLevel = defaults.MaxRiskLevel
	}
}

// 显式停用时人工触发仍受理并写明原因。没有显式规则时沿用内置开关。
func (r *RunLog) allowStartRule(p *startPlan, manual bool) bool {
	if r.opts.EnabledRules != nil {
		if enabled, declared := r.opts.EnabledRules.Enabled(p.wf); declared {
			p.manualOverride = manual && !enabled
			return enabled || manual
		}
	}
	return manual || !BuiltinDefaultDisabled(p.wf)
}

func (r *RunLog) acceptStart(rec TriggerRecord, b ExecutorBinding, p *startPlan) StartOutcome {
	r.mu.Lock()
	if out := r.duplicateStartLocked(p.wf, rec); out.Reason != "" || out.Accepted {
		r.mu.Unlock()
		return out
	}
	// 去重之后才收集待审批，出锁后派发，顺序与首步入环保持一致。
	var judgeQ []spawnReq
	defer func() {
		var needQ []RunRecord
		r.collectApprovalNeededLocked(&needQ)
		r.mu.Unlock()
		for _, sp := range judgeQ {
			r.dispatchSpawnReq(sp)
		}
		r.notifyApprovalNeeded(needQ)
	}()
	if reason := r.startLimitLocked(p, rec); reason != "" {
		return StartOutcome{Reason: reason}
	}
	if rec.queued() && (rec.QueueFork && rec.ReplayOf <= 0 || len(p.phases) == 0 || !hasQueueEntry(p, rec)) {
		return StartOutcome{Reason: "工作流缺少可调度的阶段"}
	}
	r.reserveRunLocked(p.wf, rec)
	nr, inner, plan := r.newRunLocked(p, rec, b)
	if !rec.queued() {
		judgeQ = r.startSpawnsLocked(&nr, inner, plan, rec.ReceivedAt)
	}
	if err := r.recordStartLocked(nr); err != nil {
		r.started--
		return StartOutcome{Reason: "排队记录保存失败"}
	}
	// #544 预绑定重放：fanout/嵌套子 run（dedupKey=fanout:<parent>:<itemKey>）建行后、
	// 上方 defer 派发入口节点前，把 launcher 预暂存的上下文载荷重放到真实子 run 序号——
	// 入口 inputs 冻结（agent-cli/connector-agent 派发 goroutine 内）时 memo 键已命中。
	// （run 2075 根因：绑定此前晚于 inputs 冻结——48s blocked 空运行。）
	if strings.HasPrefix(rec.DedupKey, "fanout:") {
		r.pendingBindCommitLocked(nr.Run, rec.DedupKey)
	}
	out := StartOutcome{Accepted: true, RunID: nr.Run}
	if p.manualOverride {
		out.Reason = StartReasonDisabledManual
	}
	return out
}

func (r *RunLog) duplicateStartLocked(wf string, rec TriggerRecord) (out StartOutcome) {
	if rec.RunRequest != nil {
		for i := range r.ring {
			existing := &r.ring[i]
			if existing.DedupKey == rec.DedupKey {
				if existing.RunRequest == nil || *existing.RunRequest != *rec.RunRequest || existing.ReplayOf != rec.ReplayOf {
					return StartOutcome{Reason: "同一请求键的意图或上下文已改变"}
				}
				return StartOutcome{Accepted: true, RunID: existing.Run, Reason: StartReasonDedup}
			}
			if rec.ReplayOf > 0 && existing.ReplayOf == rec.ReplayOf && existing.RunRequest != nil && !IsTerminalRunStatus(existing.Status) {
				return StartOutcome{Reason: "此来源已有一次性任务在排队或执行", RunID: existing.Run}
			}
		}
	}
	if rec.ReplayOf > 0 {
		for _, existing := range r.ring {
			if existing.Workflow == wf && existing.DedupKey == rec.DedupKey && !IsTerminalRunStatus(existing.Status) {
				return StartOutcome{Accepted: false, Reason: StartReasonDedup, RunID: existing.Run}
			}
		}
	}
	// 批事件分组去重（issue #230）：无 issue 尾段的 Repository 批触发天然以自身 dedupKey
	// 为分组键——异键各起 run；同键窗口内第二次吞掉但计数/最近锚可见。该闸必须先于父 run
	// join，否则「无 issue 分组」会把不同批事件误当同批 join 掉（17:37 零 run 的实证路径）。
	if r.dedupBatchEventLocked(wf, rec) {
		out.Reason = StartReasonDedup
		return
	}
	// 父 run 级去重（issue #227）：同批第二入口命中在途父 run → 只落 join 注释，不再新起
	// 父 run（双父=双倍 token/重复回帖/结论自相矛盾）。锁内判定+留痕，与 seq/started 同轮。
	if parentID, joinNote := r.joinGhIssueBatchLocked(wf, rec); parentID > 0 {
		r.batchJoined++
		if idx := r.indexOfRunLocked(parentID); idx >= 0 {
			run := &r.ring[idx]
			at := rec.ReceivedAt
			if at.IsZero() {
				at = time.Now()
			}
			run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeBatchJoin, At: stampNano(at), Note: joinNote})
			if r.opts.Store != nil {
				persistAppend("run 批次 join 留痕", r.opts.Store.AppendRun(runToRow(*run)))
			}
		}
		out.Reason, out.RunID = StartReasonBatchJoin, parentID
		return
	}
	// timer 轮 × 在途预备批互斥（issue #263）：17:26 起的预备父 run 仍在途时，17:42 的
	// timer 轮不再另起父 run（同批会被 inner 派发两遍）。join 判定在前——窗口内仍走 #227
	// join；本闸只补「窗口外但父 run 仍未终态」这一格。跳过三面留痕（父 run history/
	// stderr/TimerSkipped 计数），不静默。
	if r.skipTimerTickOnInFlightLocked(wf, rec) {
		out.Reason = StartReasonTimerSkip
		return
	}

	return out
}

func (r *RunLog) startLimitLocked(p *startPlan, rec TriggerRecord) string {
	wf, brk, cb := p.wf, p.brakes, p.circuit
	// 熔断闸（T-ENG-01 workflow.md §9f）：只作用 timer 直投入口（事件来源照常——事件触发
	// 是外部世界的输入不是引擎自产的故障循环重放）。锁内判（circuit 账并发安全）；抑制=
	// 触发留痕仍在、run 不落、circuitBroken 计数可见 + 最近终态 run 落 circuit-broken 轨迹行。
	if isTimerSourceRun(rec) && r.circuitGateLocked(wf, rec.ReceivedAt, cb) {
		r.circuitBroken++
		r.circuitSuppressHistoryLocked(wf, rec)
		return StartReasonCircuit
	}
	if r.opts.Brakes.Enabled && brk.Cooldown > 0 {
		key := brakeKey(wf, rec.Involved)
		if last, ok := r.lastAccepted[key]; ok && rec.ReceivedAt.Sub(last) < brk.Cooldown {
			r.braked++ // 拦阻=触发留痕仍在、run 不落（防震荡——冷却窗口语义）
			return StartReasonCooldown
		}
		r.lastAccepted[key] = rec.ReceivedAt
	}
	return ""
}

func (r *RunLog) reserveRunLocked(wf string, rec TriggerRecord) {
	r.seq++
	r.started++
	// 批事件受理行（issue #230）：受理侧与 dropped: dedup-group 行对称，run 序号可回指。
	if batchEventCandidate(wf, rec) {
		logBatchAccepted(rec, r.seq)
	}
}

func (r *RunLog) newRunLocked(p *startPlan, rec TriggerRecord, b ExecutorBinding) (RunRecord, *NodeView, *NodeView) {
	wf, source, phases, trans := p.wf, p.source, p.phases, p.trans
	view := p.spec
	var phase, status string
	var hist []HistoryRow
	var innerLand, planLand *NodeView
	if rec.queued() {
		phase, status = phases[0], RunQueued
	} else {
		phase, status, hist, innerLand, planLand = r.firstStepLocked(p, rec)
	}
	agent := view.Agent
	if phases == nil {
		phases = []string{} // 相位未投影（未声明 phases 的 object 源）：载荷形状归一为空数组（null=缺席语义，[]=声明为空——消费方可 len）
	}
	if trans == nil {
		trans = []TransitionRow{} // object 源不投影声明表：载荷形状归一同口径（新键可 len）
	}
	// R17 池选落 run：选中覆盖 workflow 级 agent 锚（节点声明优先——selector.md 规则 3 只收
	// 不宽的声明粒度方向），成功/失败都留轨迹行（"当时选了谁、为什么"可审计）。
	if p.pool != nil {
		poolNode, poolOK, poolAgent, poolReason := p.pool.node, p.pool.ok, p.pool.agent, p.pool.reason
		if poolOK {
			agent = poolAgent
			hist = append(hist, HistoryRow{From: phase, To: phase, On: EdgePoolAgentSelect,
				At: stampNano(rec.ReceivedAt), Actor: "workflow:pool",
				Note: "池选执行者 pool=" + poolNode.Pool + " selector=" + poolNode.Selector + " → " + poolAgent + "（" + poolReason + "）"})
		} else {
			agent = "" // 诚实空锚：池解析失败不谎称有执行者（缺口可见不静默）
			hist = append(hist, HistoryRow{From: phase, To: phase, On: EdgePoolAgentSelect,
				At: stampNano(rec.ReceivedAt), Actor: "workflow:pool",
				Note: "池选失败 pool=" + poolNode.Pool + " selector=" + poolNode.Selector + "（" + poolReason + "）——run.Agent 空，缺口可见"})
		}
	}
	nr := RunRecord{
		RunRequest: rec.RunRequest, Delivery: rec.Delivery, PlanInputs: rec.PlanInputs,
		Run: r.seq, Workflow: wf, WorkflowScope: view.Scope, SpecSource: source, Phases: phases, Transitions: trans,
		ApprovalMode: view.ApprovalMode, ApprovalPolicy: view.Approval, Nodes: view.Nodes,
		Phase: phase, Status: status, Brakes: p.brakes, History: hist,
		Verification: view.Verification, OnFailed: view.OnFailed, OnEscalate: view.OnEscalate, Rollback: view.Rollback,
		TriggerSeq: rec.Seq, EventID: rec.EventID, Type: rec.Type, DedupKey: rec.DedupKey,
		Route: rec.Route, Owner: rec.Owner, Target: b.Target, Involved: rec.Involved, Agent: agent, StartedAt: rec.ReceivedAt,
		ParentRun: rec.ParentRun, ReplayOf: rec.ReplayOf,
		Relations: seedRunRelationsFromInvolved(rec.Involved),
		Title:     deriveRunTitle(rec, wf, r.opts.IssueTitle), // #339 任务名（确定性源缓存命中才落——未命中异步补名）
	}
	if rec.ChangeStage != "" && rec.ChangeSystem != "" {
		nr.RunRequest = &RunRequest{System: rec.ChangeSystem, Stage: rec.ChangeStage, Intent: RedactSecrets(rec.Note),
			Context: rec.Involved, WorkflowRef: "Workflow/" + view.Scope + "/" + wf, WorkflowRevision: view.WorkflowRevision}
	}
	if rec.queued() {
		nr.queueEntry = p.entryPhase
		edge := EdgeForkQueued
		if rec.RunRequest != nil {
			nr.Title = rec.RunRequest.Title()
			if rec.ReplayOf == 0 {
				edge = EdgeOneShotQueued
			}
		}
		nr.History = append(nr.History, HistoryRow{From: phase, To: phase, On: edge, At: stampNano(rec.ReceivedAt), Actor: rec.Actor, Note: truncateRunNote(RedactSecrets(rec.Note))})
		if rec.ForkRequest != "" {
			nr.History = append(nr.History, HistoryRow{From: phase, To: phase, On: "chat-request", At: stampNano(rec.ReceivedAt), Note: RedactSecrets(rec.ForkRequest)})
		}
	} else if rec.ReplayOf > 0 {
		nr.History = append(nr.History, HistoryRow{
			From: phase, To: phase, On: "manual-replay", At: stampNano(rec.ReceivedAt),
			Actor: rec.Actor, Note: truncateRunNote(RedactSecrets(rec.Note)),
		})
	}
	if !rec.QueueFork && rec.Type == ChatTaskEvent && strings.HasPrefix(rec.Involved, "Session/cored/") && rec.Note != "" && len(rec.Note) <= 16<<10 {
		nr.History = append(nr.History, HistoryRow{From: phase, To: phase, On: "chat-request", At: stampNano(rec.ReceivedAt), Note: RedactSecrets(rec.Note)})
	}
	// Manual chat requests have no event payload to recover from the bus.
	if rec.Source == "manual" && rec.Type == schemelib.TriggerTypeManualRun && rec.ReplayOf == 0 && strings.HasPrefix(rec.Note, "chat:") {
		_, request, ok := strings.Cut(rec.Note, " ")
		if ok && strings.TrimSpace(request) != "" {
			nr.History = append(nr.History, HistoryRow{From: phase, To: phase, On: "chat-request", At: stampNano(rec.ReceivedAt), Note: RedactSecrets(request)})
		}
	}
	for _, h := range nr.History {
		if h.On == EdgeGrantRemembered {
			appendInterventionLocked(&nr, HumanIntervention{
				Kind:     InterventionGrantRemembered,
				Phase:    h.To,
				Actor:    "grant-memory",
				At:       h.At,
				Decision: "授权记忆放行",
				Content:  h.Note,
			})
		}
	}

	return nr, innerLand, planLand
}

func (r *RunLog) firstStepLocked(p *startPlan, rec TriggerRecord) (string, string, []HistoryRow, *NodeView, *NodeView) {
	phases, trans, nodes, entryPhase := p.phases, p.trans, p.spec.Nodes, p.entryPhase

	phase := ""
	status := RunTriggered
	var hist []HistoryRow
	var innerLand *NodeView // inner 落点钩子命中节点（nr 构建后统一翻挂起+派发——作用域跨出 phases 块）
	var planLand *NodeView  // plan session 落点钩子命中节点（同上——pre-advance 停步，见下方）
	if len(phases) > 0 {
		phase = string(phases[0]) // 受理投影=声明首相位（起点词先落，迁移判定在其上判）
		// 多节点入口仅按工作流声明匹配。
		if rec.Type != "" {
			entryTo, ok := entryPhase, entryPhase != ""
			if !ok {
				entryTo, ok = stepByTable(trans, phase, "entry:"+rec.Type)
			}
			if ok {
				hist = append(hist, HistoryRow{From: phase, To: entryTo, On: "entry:" + rec.Type, At: stampNano(rec.ReceivedAt)})
				phase, status = entryTo, RunRunning
			}
		}
		// inner 落点钩子（2026-11-28 批量 fan-out 用户令「judge判断哪些要下发」——与 ops/service
		// 钩子同缺口同修法）：受理入口步直落 executor=inner 执行单元且 InnerAgent 已挂接 →
		// 与 Advance 同一挂起-派发落面（入口节点=batch-judge/doc-apply 这类 judge/写入节点
		// 原先被入口步+advance 步双跳机械越过不执行）。窄口=仅 inner 且非闸锚（闸锚挂起判定
		// 优先）；命中即停步——advance 步以 status==RunRunning 为闸（下方），inner 完成回执
		// 后续轮自然沿表续行。落点行先记 hist，run 落环时随行（nr 构建后统一翻挂起）。
		if status == RunRunning && r.opts.InnerAgent != nil && Phase(phase) != AwaitingApproval {
			if node, ok := innerNodeOf(nodes, phase); ok {
				hist = append(hist, HistoryRow{From: phase, To: phase, On: EdgeInnerSpawn, At: stampNano(rec.ReceivedAt), Evidence: fmt.Sprintf("inner:pre:%s:%s", rec.DedupKey, node.Name)}) // #294-5：首派幂等键留痕（受理步 run 号未分配=以 dedupKey 锚键；重派沿 lastInnerDispatchKey 继承同键）
				status = RunSuspended
				innerLand = &node
			}
		}
		// plan session 落点钩子（2026-11-29 workflow.md §9c：apply 后第一个环节=plan session）——
		// 受理入口步直落 plan-design 节点（unit=agent/op=plan-design/executor=dsh）且 PlanSessions
		// 已挂接 → 停步挂起（status=RunSuspended 拦住下方 advance，run 停在 plan 相位不直落
		// Executing），nr 构建后统一派发重型 dsh session 启动；完成回执 PlanSignal 续行并在
		// history 行回填真实 sessionId（可见性红线）。与 inner 钩子同族前置口径，判定集正交
		// （plan-design agent vs inner）——两钩子缺席=零翻转。
		if status == RunRunning && r.opts.PlanSessions != nil && Phase(phase) != AwaitingApproval {
			if node, ok := planNodeOf(nodes, phase); ok {
				hist = append(hist, HistoryRow{From: phase, To: phase, On: EdgePlanSpawn, At: stampNano(rec.ReceivedAt)})
				status = RunSuspended
				planLand = &node
			}
		}
		// 相位推进器首段（v0.23）+显式迁移表首段（v0.25）：受理即启动信号——引擎单步迁移
		// 判定，按声明表查推进行（from=当前入口相位 on=advance）并把状态词翻转为 running
		//（stepByTable 纯查表，判定口径见包注释——序列前进=表的特例）。
		entryCLI, isCLI := agentCLINodeOf(nodes, phase)
		switch {
		case status == RunSuspended:
			return phase, status, hist, innerLand, planLand
		// A connector-backed direct entry must be dispatched by landUnitLocked
		// before its outgoing advance edge can run, even without AgentWorkRef.
		case isCLI && entryCLI.AgentWorkRef != "" || status == RunRunning && hasEntryUnit(nodes, phase):
			status = RunRunning
		default: // 受理首步 advance（v0.23 口径——triggered 无入口/running 有入口都推；仅 inner 钩子挂起拦步）
			if next, ok := stepByTable(trans, phase, EdgeAdvance); ok {
				hist = append(hist, HistoryRow{From: phase, To: next, On: EdgeAdvance, At: stampNano(rec.ReceivedAt)})
				phase, status = next, RunRunning
			}
		}
		if status == RunRunning && Phase(phase) == AwaitingApproval {
			status, hist = r.approveEntryLocked(p, rec, hist)
		}
	}

	return phase, status, hist, innerLand, planLand
}

// Only a running entry into the approval phase may consume a remembered grant.
func (r *RunLog) approveEntryLocked(p *startPlan, rec TriggerRecord, hist []HistoryRow) (string, []HistoryRow) {
	phase := string(AwaitingApproval)
	if r.gateAutoPass(p.spec.ApprovalMode) {
		if last := len(hist) - 1; last >= 0 && hist[last].To == phase {
			hist[last].Actor = "workflow:auto"
			hist[last].Note = "无草稿放行（auto 档——无人工介入点，自动放行；判定理由=无待批稿）"
		}
		return RunRunning, hist
	}
	if !r.grantRememberedLocked(p.wf, rec.Type, p.spec.Approval) {
		return RunSuspended, hist
	}
	note := "授权记忆放行（" + grantActionFor(p.wf, rec.Type) + "——rv 一致未失效；批准者=grant-memory）"
	return RunRunning, append(hist, HistoryRow{From: phase, To: phase, On: EdgeGrantRemembered, At: stampNano(rec.ReceivedAt), Actor: "grant-memory", Note: note})
}

func (r *RunLog) startSpawnsLocked(nr *RunRecord, innerLand, planLand *NodeView, at time.Time) []spawnReq {
	var judgeQ []spawnReq
	if nr.Status == RunSuspended && Phase(nr.Phase) == AwaitingApproval && r.selfApproveMode(nr.ApprovalMode) {
		if sp := r.beginSelfApproveLocked(nr); sp != nil {
			judgeQ = append(judgeQ, *sp)
		}
	}
	// inner 落点回填（innerLand 命中时——挂起态+派发请求随 run 落环同轮收口；写穿透随下方
	// run 投影 upsert 一并入库，挂起形态完整在案）。
	if innerLand != nil {
		nr.Status = RunSuspended
		nr.SuspendWhy = SuspendInner
		judgeQ = append(judgeQ, spawnReq{kind: spawnKindInner, run: *nr, node: *innerLand})
	}
	// plan session 落点回填（planLand 命中——挂起态+派发请求随 run 落环同轮收口）。
	if planLand != nil {
		nr.Status = RunSuspended
		nr.SuspendWhy = SuspendPlan
		judgeQ = append(judgeQ, spawnReq{kind: spawnKindPlan, run: *nr, node: *planLand})
	}
	if nr.Status == RunRunning && Phase(nr.Phase) != AwaitingApproval {
		if sp, _ := r.landUnitLocked(nr, nr.Phase, at, true); sp != nil {
			judgeQ = append(judgeQ, *sp)
		}
	}
	if node, ok := nodeOfPhase(nr.Nodes, nr.Phase); ok && nr.Status == RunRunning && node.PrerequisiteRef != "" {
		if sp := r.landAfterAdvanceLocked(nr, nr.Phase); sp != nil {
			judgeQ = append(judgeQ, *sp)
		}
	}

	return judgeQ
}

func (r *RunLog) recordStartLocked(nr RunRecord) error {
	if nr.Status == RunQueued && r.opts.Store != nil {
		if err := r.opts.Store.AppendRun(runToRow(nr)); err != nil {
			persistAppend("Fork 排队", err)
			return err
		}
	}
	if excess := len(r.ring) + 1 - r.opts.RingSize; excess > 0 {
		before := len(r.ring)
		r.ring = trimControlledRuns(r.ring, excess)
		r.dropped += int64(before - len(r.ring))
	}
	r.ring = append(r.ring, nr)
	r.circuitSeen[nr.Run] = string(nr.Status) // 熔断扫描基线（受理形态登记——终态迁移自下一轮起捕捉）
	// 写穿透（R-ENG §1）：run 落环同步 upsert 至挂接的 Store（run 是可演化投影——同 run
	// id 覆写最新形态；锁内同步入库与投影同序，失败只注记不翻转行为）。
	if nr.Status != RunQueued && r.opts.Store != nil {
		persistAppend("run 投影", r.opts.Store.AppendRun(runToRow(r.ring[len(r.ring)-1])))
	}
	// #339 异步补名：确定性源未命中（Title 空）且补名面（issue 标题现读/LLM 摘要）在挂接
	// 时锁外异步回填——StartRun 订阅路径零网络零 LLM（非阻塞契约）。
	if nr.Title == "" && (r.opts.IssueTitle != nil || r.opts.TitleSummarizer != nil) {
		r.asyncFillRunTitle(nr)
	}
	return nil
}

func hasEntryUnit(nodes []NodeView, phase string) bool {
	for _, n := range nodes {
		if n.Phase == phase {
			switch n.Unit {
			case schemelib.NodeUnitAgent:
				if n.AgentWorkRef != "" || n.Connector != "" || n.Provider == ProviderOpenAICLI {
					return true
				}
			case schemelib.NodeUnitConnectops, schemelib.NodeUnitNodeExecute, schemelib.NodeUnitService, schemelib.NodeUnitWorkflow:
				return true
			}
		}
	}
	return false
}
