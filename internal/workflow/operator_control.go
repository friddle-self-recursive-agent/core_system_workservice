package workflow

import (
	"fmt"
	"slices"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const (
	RunPaused          = "paused"
	RunQueued          = "queued"
	EdgeOperatorPause  = "operator-pause"
	EdgeOperatorResume = "operator-resume"
	EdgeRetryFailed    = "operator-retry"
	EdgeForkQueued     = "fork-queued"
	EdgeOneShotQueued  = "one-shot-queued"
	EdgeQueueStart     = "queue-start"
)

// PlanManaged marks runs whose stage and recovery decisions belong to the
// plan. A preparation stage can have reviewed inputs without a delivery unit.
func (run RunRecord) PlanManaged() bool {
	return run.HasReviewedInputs() || run.RunRequest != nil && run.RunRequest.Stage != ""
}

// The underlying state stays available to the existing receipt handlers. A
// worker that was already dispatched can still report success or failure.
func (run *RunRecord) visibleStatus() string {
	if run.operatorPaused && !IsTerminalRunStatus(run.Status) {
		return RunPaused
	}
	return run.Status
}

// Queued and paused records are actionable even after the normal history
// window rolls past them. Only trim the ordinary history window.
func trimControlledRuns(rows []RunRecord, excess int) []RunRecord {
	if excess <= 0 {
		return rows
	}
	// Preserve the usual history window in addition to pending controls.
	for i := 0; i < len(rows) && excess > 0; i++ {
		if rows[i].visibleStatus() == RunPaused || rows[i].Status == RunQueued {
			excess--
		}
	}
	if excess == 0 {
		return rows
	}
	// Keep the common case as a slice operation.
	for excess > 0 && rows[0].visibleStatus() != RunPaused && rows[0].Status != RunQueued {
		rows = rows[1:]
		excess--
	}
	if excess == 0 {
		return rows
	}
	keep := rows[:0]
	for i := range rows {
		if excess > 0 && rows[i].visibleStatus() != RunPaused && rows[i].Status != RunQueued {
			excess--
			continue
		}
		keep = append(keep, rows[i])
	}
	clear(rows[len(keep):])
	return keep
}

func hasQueueEntry(p *startPlan, rec TriggerRecord) bool {
	phase := p.phases[0]
	_, entry := stepByTable(p.trans, phase, "entry:"+rec.Type)
	_, advance := stepByTable(p.trans, phase, EdgeAdvance)
	node, cli := agentCLINodeOf(p.spec.Nodes, phase)
	return p.entryPhase != "" || entry || advance || cli && node.AgentWorkRef != ""
}

func (r *RunLog) beginQueuedLocked(run *RunRecord) ([]spawnReq, bool) {
	now := time.Now().UTC()
	next := *run
	plan := &startPlan{wf: run.Workflow, phases: run.Phases, trans: run.Transitions, entryPhase: run.queueEntry,
		spec: SpecView{Nodes: run.Nodes, ApprovalMode: run.ApprovalMode, Approval: run.ApprovalPolicy}}
	rec := TriggerRecord{Type: run.Type, DedupKey: run.DedupKey, ReceivedAt: now}
	phase, status, history, inner, session := r.firstStepLocked(plan, rec)
	next.History = slices.Clone(run.History)
	histAppend(&next, run.Phase, run.Phase, EdgeQueueStart)
	next.Phase, next.Status, next.queueEntry = phase, status, ""
	next.History = append(next.History, history...)
	var queue []spawnReq
	if _, expected := nodeOfPhase(next.TraceNodes, phase); expected && len(next.Nodes) == 0 {
		next.Status = RunFailed
		histAppend(&next, phase, phase, "queue-error")
		next.History[len(next.History)-1].Note = "排队恢复失败，无法读取原作用域的工作流节点"
	} else {
		queue = r.startSpawnsLocked(&next, inner, session, now)
	}
	if r.opts.Store != nil {
		if err := r.opts.Store.AppendRun(runToRow(next)); err != nil {
			persistAppend("启动排队运行", err)
			return nil, false
		}
	}
	*run = next
	return queue, true
}

func (run RunRecord) failedPhase() string {
	if run.Phase != "" && Phase(run.Phase) != Failed && containsPhase(run.Phases, run.Phase) {
		return run.Phase
	}
	for i := len(run.History) - 1; i >= 0; i-- {
		h := run.History[i]
		if Phase(h.To) == Failed && Phase(h.From) != Failed && containsPhase(run.Phases, h.From) {
			return h.From
		}
	}
	return ""
}

// Use fresh dispatch evidence for a failed step. Never synthesize a receipt
// or an approval, and never copy the old worker's identity into a new attempt.
func (r *RunLog) restartPhaseLocked(run *RunRecord, phase string) (*spawnReq, string) {
	if phase == "" || !containsPhase(run.Phases, phase) {
		return nil, "缺少可恢复的失败阶段，请 Fork 重新排队"
	}
	node, ok := nodeOfPhase(run.Nodes, phase)
	if _, hadNode := nodeOfPhase(run.TraceNodes, phase); hadNode && !ok {
		return nil, "找不到原阶段的执行节点，请检查工作流后 Fork"
	}
	run.Phase, run.Status, run.SuspendWhy = phase, RunRunning, ""
	run.SessionID, run.Worker, run.Verify = "", nil, nil
	if Phase(phase) == AwaitingApproval {
		run.Status = RunSuspended
		return nil, ""
	}
	if !ok {
		return nil, ""
	}
	if inner, found := innerNodeOf(run.Nodes, phase); found {
		if r.opts.InnerAgent == nil {
			return nil, "内部 Agent 执行器未启用"
		}
		run.Status, run.SuspendWhy = RunSuspended, SuspendInner
		histAppend(run, phase, phase, EdgeInnerSpawn)
		last := &run.History[len(run.History)-1]
		last.Evidence = InnerRequestID(*run, inner) + ":" + last.At
		return &spawnReq{kind: spawnKindInner, run: *run, node: inner}, ""
	}
	if r.subRunNode(node) && len(run.SubRuns) > 0 {
		return nil, "已有子任务，请从父流程 Fork 重新排队"
	}
	sp := r.landAfterAdvanceLocked(run, phase)
	if sp == nil && (run.Status == RunFailed || hasEntryUnit(run.Nodes, phase) || node.Unit == schemelib.NodeUnitAgent) {
		return nil, "无法重新派发该节点，请检查执行器和流程定义"
	}
	if sp != nil {
		sp.retry = true
		if override := run.nodeOverrideOf(phase); override != "" {
			sp.node, _ = mergeNodeOverride(sp.node, override)
		}
	}
	return sp, ""
}

// Service spawners may block on a remote session. The HTTP request only
// waits for durable acceptance, as in ManualResume.
func (r *RunLog) dispatchOperatorSpawn(sp spawnReq) {
	go func() {
		defer func() { _ = recover() }()
		r.dispatchSpawnReq(sp)
	}()
}

// ControlRun serializes operator transitions with Advance. A rejected write
// cannot expose a half-changed state or dispatch a node.
func (r *RunLog) ControlRun(id int64, action, expected, actor string) ManualOutcome {
	out := ManualOutcome{Run: id, Action: action}
	if id <= 0 || r == nil {
		out.Reason = "无效的运行编号"
		return out
	}
	if !lockMuBounded(&r.mu, manualResumeLockBudget) {
		out.Reason = "引擎繁忙，请重试"
		out.Busy = true
		return out
	}
	var sp *spawnReq
	var approvals []RunRecord
	defer func() {
		r.mu.Unlock()
		if out.Applied {
			if sp != nil {
				r.dispatchOperatorSpawn(*sp)
			}
			r.notifyApprovalNeeded(approvals)
		}
	}()
	idx := r.indexOfRunLocked(id)
	var run RunRecord
	if idx >= 0 {
		run = r.ring[idx]
	} else if r.opts.Store != nil && action == "resume" {
		rows, err := r.opts.Store.ListRuns(1, id-1)
		if err != nil {
			out.Reason = "读取历史运行失败"
			return out
		}
		if len(rows) == 1 && rows[0].Run == id && rows[0].Status == RunFailed {
			run = runFromRow(rows[0])
			if r.opts.Specs != nil && !run.HasReviewedInputs() {
				r.restoreRunNodes(&run)
			}
		}
	}
	if run.Run != id {
		out.Reason = "找不到可操作的运行"
		return out
	}
	status := run.visibleStatus()
	if expected != "" && expected != status {
		out.Reason = "运行状态已变化，请刷新后重试"
		return out
	}
	if run.PlanManaged() {
		out.Reason = "请通过交付计划控制此运行"
		return out
	}
	run.History = slices.Clone(run.History)
	run.Interventions = slices.Clone(run.Interventions)
	edge, note, phase := "", "", run.Phase
	switch {
	case action == "pause" && (status == RunRunning || status == RunSuspended || status == RunQueued || status == RunTriggered):
		run.operatorPaused = true
		edge, note = EdgeOperatorPause, "手动暂停"
	case action == "resume" && status == RunPaused:
		run.operatorPaused = false
		edge, note = EdgeOperatorResume, "恢复原运行"
	case action == "resume" && status == RunFailed:
		if run.RunRequest != nil && len(run.Nodes) == 0 {
			out.Reason = "原版本不可用，请重新 Fork 一次性任务"
			return out
		}
		if run.ParentRun != 0 {
			out.Reason = "请从父流程恢复，避免重复汇聚子任务"
			return out
		}
		if run.Worker != nil && (run.Worker.Process != "exited" || run.Worker.WorkspaceLock != "released") {
			out.Reason = "工作进程尚未退出或工作区未释放"
			return out
		}
		run.operatorPaused, run.heldLanding, run.recoverOnResume = false, "", false
		phase = run.failedPhase()
		edge, note = EdgeRetryFailed, "重新执行失败阶段"
	default:
		out.Reason = fmt.Sprintf("当前状态 %s 不允许此操作", status)
		return out
	}
	histAppend(&run, run.Phase, phase, edge)
	last := &run.History[len(run.History)-1]
	last.Actor, last.Note = actor, note
	appendInterventionLocked(&run, HumanIntervention{Kind: edge, Actor: actor, Phase: phase, At: last.At, Decision: note})
	if edge == EdgeRetryFailed || edge == EdgeOperatorResume && run.recoverOnResume {
		run.recoverOnResume = false
		sp, out.Reason = r.restartPhaseLocked(&run, phase)
		if out.Reason != "" {
			return out
		}
	} else if edge == EdgeOperatorResume && run.heldLanding != "" {
		next := run.heldLanding
		run.heldLanding = ""
		sp = r.landAfterAdvanceLocked(&run, next)
	}
	if r.opts.Store != nil {
		if err := r.opts.Store.AppendRun(runToRow(run)); err != nil {
			out.Reason = "未能保存运行状态"
			return out
		}
	}
	if idx >= 0 {
		r.ring[idx] = run
	} else {
		r.ring = append(r.ring, run)
	}
	if edge == EdgeRetryFailed {
		r.clearApprovalNeededLocked(id)
		r.circuitSeen[id] = run.Status
		delete(r.runBatchSeen, id)
	}
	r.collectApprovalNeededLocked(&approvals)
	out.Status = run.visibleStatus()
	out.Applied = true
	return out
}
