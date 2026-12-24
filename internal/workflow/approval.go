// approval.go —— 自动审批实际判决执行面（2026-11-28 用户裁定「自动审批未接线」修复 / workservice #4）。
//
// 旧行为：spec.approval.mode=agent 与 auto 同词——闸锚盲放行，无判决、无 DocumentDiff、
// 无风险回退。新行为：mode=agent 落 AwaitingApproval 即挂起（suspendWhy=self-approve），
// 锁外派发 ops_core_inner_agent 实际判决决（按 autoCriteria）；产物 DocumentDiff
// inneragent-approval-run<N> 同名幂等；通过→ApprovalGranted 沿声明表续行，驳回→
// ApprovalRejected 终态；风险超 maxRiskLevel（缺省 low）/判决失败→保持挂起回退人审
// （SuspendWhy 清空+人审判决文档+ApprovalNeeded 上报）。auto 仍盲放行；human 行为不变。
//
// 零翻转口径：RunOptions.ApprovalJudge 未挂接（nil）=旧形态（agent 仍自动放行），
// 装配层显式挂接才生效——与 VerifyGate/ServiceSpawns/InnerAgent 同范式。
package workflow

import (
	"fmt"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const (
	// SuspendSelfApprove 挂起原因词（RunRecord.SuspendWhy）——自动审批判决小 agent 执行窗口。
	SuspendSelfApprove = "self-approve"
	// EdgeApprovalJudge 判决派发轨迹行（history on——挂起同轮留痕，新载荷键=代际判别器）。
	EdgeApprovalJudge = "approval-judge"
	// EdgeApprovalEscalate 超险/判决失败回退人审轨迹行。
	EdgeApprovalEscalate = "approval-escalate"
	// EdgeApprovalTimeout 审批挂起超时轨迹行（issue #26——无人批超 TTL 自动终态留痕）。
	EdgeApprovalTimeout = "approval-timeout"
	// EdgeEscalateRejected 升级停等驳回终态轨迹行（#318——人裁「不要继续」，Paused+escalate
	// run 经 ApprovalRejected 落 Failed 终态；与 escalate-resume 续行成对的动作留痕词）。
	EdgeEscalateRejected = "escalate-rejected"
)

// approvalSuspendTimeout 审批挂起超时缺省阈值（issue #26）：gh-issue-trigger 批量派发下
// approval-gate 对每个子 run 各挂一条 AwaitingApproval，且挂起无 TTL/超时闸——垃圾审批
// 永不清理、inbox 越滚越大（ApprovalNeeded 积压 46 条实证）。超阈值无人批 → 失败终态
// （缺口可见，不在 inbox 无限堆积）；RunOptions.ApprovalSuspendTimeout>0 可覆盖缺省。
const approvalSuspendTimeout = 6 * time.Hour

// ApprovalVerdict 自动审批判决结果（实现侧=ops_core_inner_agent 直调 Provider 解析 JSON 产出；
// 引擎只消费机器形态，不做即兴解释）。
type ApprovalVerdict struct {
	Granted bool   // 依 autoCriteria 判定是否自动批准
	Risk    string // low|medium|high（不可解析=high 失败收敛）
	Reason  string // 人话理由（落 DocumentDiff verdict）
	DocName string // 判决 DocumentDiff 名（inneragent-approval-run<N>——观测锚）
	// Criteria 六判据逐项判定形态（R-ENG-10——键=判据名，值=满足|不满足|不确定；
	// 2026-11-29 #46 接线；权威释义在 rule_eng，此处只载形态防双源漂移）。
	Criteria map[string]string
	// SelfJudged 判据外风险自判放行标记（2026-12-01 用户令「escalate 要做成自己判断是否 ok 然后又报告」）：
	// 判决侧对 medium/low 判据外风险自判放行时置位——本闸不再按 maxRisk 覆盖转人工（high 不置位，
	// 仍走超险转人工）。报告双留痕=判决文档 Reason 的 [auto-ok+report] 形态。
	SelfJudged bool
}

// ApprovalJudge 自动审批判决契约（实现侧异步执行——引擎只派发不等待；同名幂等/产物入库
// 归实现侧自管）。RunRecord.ApprovalPolicy 随 run 快照传入，零文档库 IO 依赖。
type ApprovalJudge interface {
	JudgeApproval(run RunRecord, policy ApprovalPolicy, objKey string) (ApprovalVerdict, error)
}

// ApprovalVerdictStaleness 可选判决时效面（#229）：实现侧判定同名既有判决是否已失效
// （规则代次/审批策略指纹/escalate TTL）。存量挂起清理挂起只重派需要重判的 run——有效
// escalate 不因每次扫描重复挂卡/重复事件；未实现=既有行为（全部派发，旧实现零翻转）。
type ApprovalVerdictStaleness interface {
	ApprovalVerdictStale(run RunRecord, policy ApprovalPolicy) (bool, string)
}

// riskOrdinal 风险序（low<medium<high；未知/空=high——判决形态不可解析时失败收敛回人审）。
func riskOrdinal(risk string) int {
	switch risk {
	case "low":
		return 0
	case "medium":
		return 1
	case "high":
		return 2
	default:
		return 2
	}
}

// riskExceeds 判决风险是否超策略上限（上限缺省 low——scheme approvalGate 强制默认）。
func riskExceeds(risk, max string) bool {
	if max == "" {
		max = "low"
	}
	return riskOrdinal(risk) > riskOrdinal(max)
}

// RiskExceeds 导出判定面（装配层/判决实现侧共用同一风险序口径，零双源）。
func RiskExceeds(risk, max string) bool { return riskExceeds(risk, max) }

// approvalSuspendedTooLong 审批挂起时长判定（History 末个「落闸锚」行起算——纯查投影；
// 无落闸锚行=不判超时防御）。落闸锚行=To=AwaitingApproval（advance 落锚 / ApprovalNeeded
// 提升挂起 / 自动审批超险回退重挂 同口径）；At=RFC3339Nano。末行之后的 judgement/escalate
// 行 To 同为 AwaitingApproval 会刷新起算点（重新等人重新计时——不误杀刚回退的人审）。
func approvalSuspendedTooLong(hist []HistoryRow, limit time.Duration) bool {
	at := approvalEnteredAt(hist)
	return !at.IsZero() && time.Since(at) > limit
}

func approvalEnteredAt(hist []HistoryRow) time.Time {
	for i := len(hist) - 1; i >= 0; i-- {
		if hist[i].To == string(AwaitingApproval) {
			at, _ := time.Parse(time.RFC3339Nano, hist[i].At)
			return at
		}
	}
	return time.Time{}
}

// approvalTimeoutOf 生效审批挂起超时阈值（RunOptions 显式值>0 覆盖缺省；零值/负值=缺省）。
func (r *RunLog) approvalTimeoutOf() time.Duration {
	if r.opts.ApprovalSuspendTimeout > 0 {
		return r.opts.ApprovalSuspendTimeout
	}
	return approvalSuspendTimeout
}

// selfApproveMode 该 run 是否走实际判决决通路（审批面挂接 judge ∧ mode=agent）。
func (r *RunLog) selfApproveMode(mode string) bool {
	return mode == "agent" && r.opts.ApprovalJudge != nil
}

// gateAutoPass 闸锚是否盲放行（auto 恒放行；agent 仅 judge 缺席时保留旧形态零翻转）。
func (r *RunLog) gateAutoPass(mode string) bool {
	return mode == "auto" || (mode == "agent" && r.opts.ApprovalJudge == nil)
}

// beginSelfApproveLocked 闸锚实际判决决窗口开启（调用方持 r.mu）：挂起细分形态=self-approve、
// 落 approval-judge 轨迹行、登记在途防重复；返回派发请求（出锁后 dispatchSpawnReq）。
// 已在途/非闸锚挂起=返回 nil（幂等防御——重启/重复 ApprovalNeeded 不重复调 LLM）。
func (r *RunLog) beginSelfApproveLocked(run *RunRecord) *spawnReq {
	if Phase(run.Phase) != AwaitingApproval || run.Status != RunSuspended {
		return nil
	}
	if r.selfApproveInFlight == nil {
		r.selfApproveInFlight = map[int64]bool{}
	}
	if r.selfApproveInFlight[run.Run] {
		return nil
	}
	r.selfApproveInFlight[run.Run] = true
	run.SuspendWhy = SuspendSelfApprove
	run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeApprovalJudge, At: stampNano(time.Now())})
	return &spawnReq{kind: spawnKindApprovalJudge, run: *run}
}

// ApprovalVerdictDone 判决回执入口（实现侧锁外调用）：命中 self-approve 挂起窗口才落迁移。
// 通过→ApprovalGranted 声明边续行；驳回→ApprovalRejected 声明边终态；风险超限/判决缺席
// →回退人审（SuspendWhy 清空、ApprovalNeeded 上报、人审判决文档派发）。返回是否消费。
func (r *RunLog) ApprovalVerdictDone(runID int64, v ApprovalVerdict) bool {
	r.mu.Lock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		r.mu.Unlock()
		return false
	}
	run := &r.ring[idx]
	if run.Status != RunSuspended || run.SuspendWhy != SuspendSelfApprove || Phase(run.Phase) != AwaitingApproval {
		r.mu.Unlock()
		return false // 已被人批/驳回/重启=幂等 noop
	}
	delete(r.selfApproveInFlight, runID)
	r.clearApprovalNeededLocked(runID) // #168(5)：判决消费窗口=闸锚离开（重挂=新代次重新上报 ApprovalNeeded）
	var fallback *spawnReq
	var needQ []RunRecord // #168：判决同轮新挂起的闸锚（出锁后统一上报 ApprovalNeeded）
	docRef := ""
	if v.DocName != "" {
		docRef = "DocumentDiff/global/" + v.DocName
	}
	if riskExceeds(v.Risk, run.ApprovalPolicy.MaxRiskLevel) && !v.SelfJudged {
		// 超险/不可解析：保持挂起转人工（审批提升通路不变），生成人审 DocumentDiff。
		run.SuspendWhy = "" // 人审挂起（缺省形态）
		at := stampNano(time.Now())
		run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase, On: EdgeApprovalEscalate, At: at, Actor: "agent:ops_core_inner_agent", Note: truncateRunNote(v.Reason)})
		appendInterventionLocked(run, HumanIntervention{
			Kind:     InterventionApprovalEscalated,
			Phase:    run.Phase,
			Actor:    "agent:ops_core_inner_agent",
			At:       at,
			Decision: "超险转人工审批",
			Content:  v.Reason,
			DocRef:   docRef,
		})
		if r.opts.DiffSummarizer != nil {
			fallback = &spawnReq{kind: spawnKindDiffDoc, run: *run}
		}
	} else if v.Granted {
		if next, ok := stepByTable(run.Transitions, run.Phase, SignalResume); ok {
			histAppend(run, run.Phase, next, SignalResume)
			last := &run.History[len(run.History)-1]
			last.Actor = "agent:ops_core_inner_agent"
			last.Note = truncateRunNote(v.Reason)
			appendInterventionLocked(run, HumanIntervention{
				Kind:     InterventionApprovalSelf,
				Phase:    run.Phase,
				Actor:    "agent:ops_core_inner_agent",
				At:       last.At,
				Decision: "自动审批放行",
				Content:  v.Reason,
				DocRef:   docRef,
			})
			run.Phase = next
			run.Status = RunRunning
			if Phase(next) == AwaitingApproval {
				if r.selfApproveMode(run.ApprovalMode) {
					if sp := r.beginSelfApproveLocked(run); sp != nil {
						fallback = sp // 连续闸锚：下一段再判
					}
				} else {
					run.Status = RunSuspended
				}
			}
		} else {
			// 声明表缺批准边=零动作防御（不即兴越迁），保持挂起回退人审。
			run.SuspendWhy = ""
			fallback = &spawnReq{kind: spawnKindDiffDoc, run: *run}
		}
	} else {
		if to, ok := stepByTable(run.Transitions, run.Phase, SignalReject); ok {
			histAppend(run, run.Phase, to, SignalReject)
			last := &run.History[len(run.History)-1]
			last.Actor = "agent:ops_core_inner_agent"
			last.Note = truncateRunNote(v.Reason)
			appendInterventionLocked(run, HumanIntervention{
				Kind:     InterventionApprovalRejected,
				Phase:    run.Phase,
				Actor:    "agent:ops_core_inner_agent",
				At:       last.At,
				Decision: "自动审批驳回",
				Content:  v.Reason,
				DocRef:   docRef,
			})
			run.Phase, run.Status = to, RunFailed
			r.notifyParentLocked(run) // 子 run 自动审批驳回→父 join（#6）
		} else {
			run.SuspendWhy = "" // 缺驳回边=保持挂起转人工
			fallback = &spawnReq{kind: spawnKindDiffDoc, run: *run}
		}
	}
	if v.DocName != "" {
		// #276：自动审批判决文档显式挂入节点产物，确保任何审批节点产物可见。
		found := false
		for _, a := range run.NodeArtifacts {
			if a.Kind == schemelib.KindDocumentDiff && a.Name == v.DocName {
				found = true
				break
			}
		}
		if !found {
			run.NodeArtifacts = append(run.NodeArtifacts, NodeArtifact{
				Node: "approval-gate", Phase: string(AwaitingApproval),
				Kind: schemelib.KindDocumentDiff, Scope: "global", Name: v.DocName,
				Role: "verdict", Summary: truncateRunNote(v.Reason), At: stampNano(time.Now()),
			})
		}
	}
	if r.opts.Store != nil {
		persistAppend("run 自动审批判决", r.opts.Store.AppendRun(runToRow(*run)))
	}
	r.selfApproved++
	r.collectApprovalNeededLocked(&needQ) // #168：判决迁移落定后的新挂起代次同轮收集（回退人审重挂）
	r.mu.Unlock()
	if fallback != nil {
		r.dispatchSpawnReq(*fallback)
	}
	r.notifyApprovalNeeded(needQ)
	return true
}

// dispatchApprovalJudge 自动审批判决派发（锁外 goroutine——LLM 阻塞不持 run 锁；panic 屏蔽
// 防实现侧崩运行环）。判决完成回执 ApprovalVerdictDone；失败/异常=保持挂起并回退人审，
// 由 JudgeSuspendedApprovals 或人介入重试，不编造批准。
func (r *RunLog) dispatchApprovalJudge(sp spawnReq) {
	if r.opts.ApprovalJudge == nil {
		return
	}
	go func(run RunRecord) {
		defer func() { _ = recover() }()
		v, err := r.opts.ApprovalJudge.JudgeApproval(run, run.ApprovalPolicy, run.Involved)
		if err != nil || v.Risk == "" {
			// 失败收敛：风险形态缺席=high（riskExceeds 未知词按 high），显式赋值走回退人审。
			v = ApprovalVerdict{Risk: "high", Reason: fmt.Sprintf("（判决失败——%v）", err), DocName: v.DocName}
		}
		if r.opts.OnApprovalVerdict != nil {
			r.opts.OnApprovalVerdict(run, v) // 审计事件发布（锁外——装配层走 eventpub/bus）
		}
		r.ApprovalVerdictDone(run.Run, v)
	}(sp.run)
}

// JudgeSuspendedApprovals 存量挂起 run 批量判决清理挂起（issue #4 的 85 个挂起 run 通路）：
// 扫环内 agent 模式 ∧ 闸锚挂起（含旧 self-approve 在途重放），按上限逐条派发判决。
// #229：判决实现声明时效面时，人审挂起只在既有判决过期（规则代次/策略指纹/TTL）才重派；
// self-approve 在途重放不看过期判定（判决可能已入库、迁移未消费，必须补消费）。
// 返回派发数/跳过数。仅派发入口，判定/迁移仍走 ApprovalVerdictDone（同一落点无双源）。
func (r *RunLog) JudgeSuspendedApprovals(limit int) (dispatched, skipped int) {
	staleJudge, hasStaleJudge := r.opts.ApprovalJudge.(ApprovalVerdictStaleness)

	// 锁内只做快照；时效判定要读文档库，必须在锁外（不阻塞推进/查询面）。
	var cands []RunRecord
	r.mu.Lock()
	for i := len(r.ring) - 1; i >= 0; i-- {
		run := &r.ring[i]
		if run.Status != RunSuspended || Phase(run.Phase) != AwaitingApproval || run.ApprovalMode != schemelib.ApprovalModeAgent {
			continue
		}
		if !r.selfApproveMode(run.ApprovalMode) || r.selfApproveInFlight[run.Run] {
			skipped++
			continue
		}
		cands = append(cands, *run)
	}
	r.mu.Unlock()

	for _, cand := range cands {
		if limit > 0 && dispatched >= limit {
			break
		}
		if hasStaleJudge && cand.SuspendWhy != SuspendSelfApprove {
			if need, _ := staleJudge.ApprovalVerdictStale(cand, cand.ApprovalPolicy); !need {
				skipped++
				continue
			}
		}
		// 锁外判定窗口内 run 可能已被人批/推进/别的轮认领——锁内复验后再开判决窗口。
		r.mu.Lock()
		idx := r.indexOfRunLocked(cand.Run)
		if idx < 0 {
			r.mu.Unlock()
			skipped++
			continue
		}
		run := &r.ring[idx]
		if run.Status != RunSuspended || Phase(run.Phase) != AwaitingApproval || run.ApprovalMode != schemelib.ApprovalModeAgent {
			r.mu.Unlock()
			skipped++
			continue
		}
		sp := r.beginSelfApproveLocked(run)
		if sp == nil {
			r.mu.Unlock()
			skipped++
			continue
		}
		if r.opts.Store != nil {
			persistAppend("run 批量判决派发", r.opts.Store.AppendRun(runToRow(*run)))
		}
		r.mu.Unlock()
		r.dispatchApprovalJudge(*sp)
		dispatched++
	}
	return dispatched, skipped
}
