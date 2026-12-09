// stale.go —— AwaitingApproval 僵尸 run 回收闸（issue #33：等待对象已终态/失效仍挂起）。
//
// 现象：core-workflow 等 run 落 AwaitingApproval 人审闸锚后长期 suspended，等待的审批对象
// 已 rejected/删除/过时却无人收敛，污染 runs 列表并抬高 inbox 审批计数。本文件把「一次性
// 扫面 + 慎重终态化」落为引擎可验的机械判定，口径与 inner 挂起超时闸（advance.go）同款：
//
//   - 扫描面：只作用 **人审挂起**（status=suspended ∧ phase=AwaitingApproval ∧
//     SuspendWhy 空——自审批/service/inner/ops/fanout 各有独立超时/回执语义，不在此管辖）；
//   - 两个阈值（2026-11-28 用户裁决，保守取向）：挂起 ≥24h 且审批记录 rejected/invalid
//     → 终态 failed（挂起因由如实记录）；挂起 ≥72h 且无审批记录 → NeedsHuman 事件 + 保持
//     挂起（人工裁决，不冒充终态）；
//   - 判定需外部权威面（approval_log + 对象现值），以 StaleApprovalLookup 回调注入——本包
//     零外部依赖、纯判定；判定失败（err）一律按「无记录」保守处理（不误杀活体审批）；
//   - 留痕：终态化/上报都追加 History 行（on=stale-approval-timeout / stale-need-human），
//     写穿透随行（Store 挂接时），NeedsHuman 仅首次上报（History 标记去重——不做事件风暴）；
//   - 能力增量零翻转：判定面未挂接（RunOptions.StaleApproval.Get==nil）时所有既有行为面零变化。
//
// 与批量面（corectl runs --stale/--fail、POST /v1/workflows/runs/reap）共用 ReapStale 单一
// 真相：fail=false=只读报告（慎重），fail=true=落终态/事件标记；写面走同一 run 投影链留痕。
package workflow

import "time"

const (
	// StaleRejectAfter 审批记录已 rejected/失效的终态化门槛（挂起时长 ≥ 本值才终态）。
	StaleRejectAfter = 24 * time.Hour
	// StaleNeedHumanAfter 无审批记录时上报 NeedsHuman 的门槛（保持挂起，人工裁决）。
	StaleNeedHumanAfter = 72 * time.Hour

	// EdgeStaleApprovalTimeout 终态化的运行轨迹行事件名（审计留痕）。
	EdgeStaleApprovalTimeout = "stale-approval-timeout"
	// EdgeStaleNeedHuman NeedsHuman 上报的运行轨迹行事件名（一次性去重锚）。
	EdgeStaleNeedHuman = "stale-need-human"
	// SuspendStale 终态化后 SuspendWhy 留痕词（挂起因由如实记录——stale=僵尸回收，非人审
	// 判决词，不冒充 ApprovalRejected；人审原词形在 History.note 与报告 Reason 中保留）。
	SuspendStale = "stale"
)

// ApprovalState 审批记录状态词（由注入的判定面从 approval_log + 对象现值判定）：
//
//	""         无审批记录（或判定失败——保守同值）
//	pending    审批记录在途（不作为终态化依据）
//	granted    已批准（不作为终态化依据——run 应由批准信号续行，本闸不抢）
//	rejected   审批已驳回（终态化依据）
//	invalid    审批对象已删除/终态/失效（终态化依据）
type ApprovalState string

const (
	ApprovalNone     ApprovalState = ""
	ApprovalPending  ApprovalState = "pending"
	ApprovalGranted  ApprovalState = "granted"
	ApprovalRejected ApprovalState = "rejected"
	ApprovalInvalid  ApprovalState = "invalid"
)

// Terminal 审批记录是否已终态/失效（终态化判据的第一层）。
func (s ApprovalState) Terminal() bool {
	return s == ApprovalRejected || s == ApprovalInvalid
}

// StaleThresholds 僵尸判定阈值（零值分量归一为缺省——调用方可只覆盖其一）。
type StaleThresholds struct {
	RejectAfter    time.Duration // ≤0 → StaleRejectAfter
	NeedHumanAfter time.Duration // ≤0 → StaleNeedHumanAfter
}

// DefaultStaleThresholds 缺省阈值（24h/72h）。
func DefaultStaleThresholds() StaleThresholds {
	return StaleThresholds{RejectAfter: StaleRejectAfter, NeedHumanAfter: StaleNeedHumanAfter}
}

func (t StaleThresholds) normalized() StaleThresholds {
	if t.RejectAfter <= 0 {
		t.RejectAfter = StaleRejectAfter
	}
	if t.NeedHumanAfter <= 0 {
		t.NeedHumanAfter = StaleNeedHumanAfter
	}
	return t
}

// StaleApprovalLookup 审批记录判定回调：involved=run 涉及对象键（kind/scope/name）→
// 状态 + 是否命中权威面。返回 error 视为无记录（保守不终态化）。
type StaleApprovalLookup func(involved string) (ApprovalState, error)

// StaleApprovalOptions 僵尸回收挂接项（RunOptions 可选能力；零值=关断）。
type StaleApprovalOptions struct {
	Get        StaleApprovalLookup // 判定面（nil=关断，既有行为面零翻转）
	Thresholds StaleThresholds     // 阈值（零值=缺省）
}

// StaleAction 判定动作词（报告与批量面同源）。
const (
	StaleKeep      = "keep"       // 不动（活体/不到阈值/已上报）
	StaleFail      = "fail"       // 终态化（rejected/invalid 且超 24h）
	StaleNeedHuman = "need-human" // 上报 NeedsHuman + 保持挂起（无记录且超 72h）
)

// StaleDecision 单 run 判定结果（报告行；Applied=本次是否真的落了写/标记）。
type StaleDecision struct {
	Run      int64         `json:"run"`
	Workflow string        `json:"workflow"`
	Involved string        `json:"involved"`
	Phase    string        `json:"phase"`
	Age      time.Duration `json:"ageNs"`    // 挂起时长（纳秒——机械可验，报告面另出人类可读）
	Approval ApprovalState `json:"approval"` // 判定面给出的审批状态
	Action   string        `json:"action"`   // keep|fail|need-human
	Reason   string        `json:"reason"`   // 如实挂起/上报因由
	Applied  bool          `json:"applied"`  // fail=已落终态；need-human=已落上报标记
}

// StaleReapReport 一次扫面的汇总（批量面/引擎计数共用）。
type StaleReapReport struct {
	Scanned   int             `json:"scanned"`   // 扫到的挂起人审 run 数
	Failed    int             `json:"failed"`    // 已终态化数（fail=true 才非 0）
	NeedHuman int             `json:"needHuman"` // 需人工裁决数（含已上报过的——Applied 区分）
	Kept      int             `json:"kept"`      // 活体/不到阈值数
	Decisions []StaleDecision `json:"decisions"` // 逐条判定（旧→新）
}

// isStaleCandidate 是否僵尸回收管辖面（人审挂起；自审批/service/inner/ops/fanout 不在此列）。
func isStaleCandidate(run RunRecord) bool {
	return run.Status == RunSuspended && Phase(run.Phase) == AwaitingApproval && run.SuspendWhy == ""
}

// hasHistoryEdge run 轨迹是否已有某事件行（NeedsHuman 一次性上报去重锚）。
func hasHistoryEdge(run RunRecord, on string) bool {
	for _, h := range run.History {
		if h.On == on {
			return true
		}
	}
	return false
}

// classifyStale 纯判定（给定 run/时刻/审批状态/阈值 → 动作 + 因由）。不修改 run。
func classifyStale(run RunRecord, now time.Time, state ApprovalState, th StaleThresholds) (string, string) {
	if !isStaleCandidate(run) {
		return StaleKeep, ""
	}
	age := now.Sub(run.StartedAt)
	if age < 0 { // 时钟回拨/启动时刻异常 → 保守不动
		return StaleKeep, ""
	}
	th = th.normalized()
	if state.Terminal() && age >= th.RejectAfter {
		return StaleFail, "审批记录 " + string(state) + " 且挂起 " + age.String() + "（≥" + th.RejectAfter.String() + "）→ 终态 failed，因由如实留痕"
	}
	if state == ApprovalNone && age >= th.NeedHumanAfter {
		if hasHistoryEdge(run, EdgeStaleNeedHuman) {
			return StaleKeep, "" // 已上报过——不重复刷事件
		}
		return StaleNeedHuman, "无审批记录且挂起 " + age.String() + "（≥" + th.NeedHumanAfter.String() + "）→ NeedsHuman 保持挂起待人工裁决"
	}
	return StaleKeep, ""
}

// ReapStale 一次性扫面（线程安全；批量面与引擎 Advance 共用的单一判定真相）。
//   - fail=false：只读报告（不修改 run/不写穿透）——corectl runs --stale 的慎重面；
//   - fail=true：终态化 rejected/invalid 超阈 run（History 留痕 + 写穿透 + 父 join 唤醒）、
//     对无记录超阈 run 落 NeedsHuman 上报标记（一次性去重）——corectl runs --fail / 引擎拍。
//
// lookup=nil=关断（零扫描零翻转）；判定 err 按无记录保守处理。
func (r *RunLog) ReapStale(now time.Time, lookup StaleApprovalLookup, th StaleThresholds, fail bool) StaleReapReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reapStaleLocked(now, lookup, th, fail)
}

// reapStaleLocked 判定+落账的锁内实现（调用方持 r.mu）。
func (r *RunLog) reapStaleLocked(now time.Time, lookup StaleApprovalLookup, th StaleThresholds, fail bool) StaleReapReport {
	rep := StaleReapReport{Decisions: []StaleDecision{}}
	if lookup == nil {
		return rep
	}
	for i := range r.ring {
		run := &r.ring[i]
		if !isStaleCandidate(*run) {
			continue
		}
		rep.Scanned++
		state, err := lookup(run.Involved)
		if err != nil || state == "" {
			state = ApprovalNone // 判定失败/无记录=保守同值（不误杀活体审批）
		}
		action, reason := classifyStale(*run, now, state, th)
		d := StaleDecision{
			Run: run.Run, Workflow: run.Workflow, Involved: run.Involved, Phase: run.Phase,
			Age: now.Sub(run.StartedAt), Approval: state, Action: action, Reason: reason,
		}
		switch action {
		case StaleFail:
			if fail {
				at := stampNano(now)
				run.History = append(run.History, HistoryRow{
					From: run.Phase, To: string(Failed), On: EdgeStaleApprovalTimeout, At: at, Note: reason,
				})
				run.Phase = string(Failed)
				run.Status = RunFailed
				run.SuspendWhy = SuspendStale        // 挂起因由如实记录（不冒充 ApprovalRejected 人审判决）
				r.clearApprovalNeededLocked(run.Run) // #168(5)：僵尸回收终态清旧挂起代次
				d.Applied = true
				rep.Failed++
				if r.opts.Store != nil {
					persistAppend("run 僵尸审批终态", r.opts.Store.AppendRun(runToRow(*run)))
				}
				r.notifyParentLocked(run) // 子 run 终态→父 join（fanout #6——不永久卡父 run）
			}
		case StaleNeedHuman:
			rep.NeedHuman++
			if fail {
				// 上报标记随 run 留痕（一次性）——事件由调用方按 Applied 行发（引擎拍走
				// OnStaleNeedHuman 钩子，批量面走 apiserver publisher），本包零事件依赖。
				run.History = append(run.History, HistoryRow{
					From: run.Phase, To: run.Phase, On: EdgeStaleNeedHuman, At: stampNano(now), Note: reason,
				})
				d.Applied = true
				if r.opts.Store != nil {
					persistAppend("run 僵尸审批 NeedsHuman 上报", r.opts.Store.AppendRun(runToRow(*run)))
				}
			}
		default:
			rep.Kept++
		}
		rep.Decisions = append(rep.Decisions, d)
	}
	return rep
}
