// suspendedstall460.go —— 挂起停滞主动探测闸（2026-12-09 用户裁定）：
//
//	「卡死的 suspended 超时（默认 30 分钟无任何进度反馈）后应该有主动探测流程来纠正状态。
//	 纠正不了或者获得不了状态就是 fail。」
//
// 既有分型闸（inner 15m / connectops 15m / service 30m+pid 探活 / 审批 6h）只覆盖各自
// SuspendWhy 形态，且都要求实现侧执行器在册——执行器缺席（装配未接线/旧代 run/新形态）
// 的 suspended 永远无人收口（#439-#442 防重复死锁同期实证：僵尸 suspended 靠人工 DB 手术）。
// 本闸=兜底收口面：
//
//	① 进度判定：最近 History 行 At（无 History=StartedAt）距今超阈值（缺省 30m，
//	   RunOptions.SuspendedStallTimeout 可覆盖）=停滞；
//	② 主动探测纠正（strike 1）：留 stall-probe 介入点后走 ManualResume 既有通路自动纠正
//	   ——先 respawn（节点可落点=真实重派），被拒再 skip（跳过等待按声明表续行）；
//	   Busy（锁滞留）=本轮不动下轮再试；纠正即重新计时；
//	③ 纠正不了（两动作都被拒）或纠正后仍停滞超阈值（strike 2）=失败终态（缺口可见）+
//	   notifyParent（父 join 不永久卡死）。
//
// AwaitingApproval 相位不进本闸：agent 模式有 JudgeSuspendedApprovals 5min 重判轮、human
// 模式 6h 审批超时闸兜底——人工审批窗不是「卡死」，30min 杀人审会误伤。
package workflow

import (
	"fmt"
	"time"
)

// DefaultSuspendedStallTimeout 挂起停滞判定缺省阈值（用户裁定缺省 30 分钟）。
const DefaultSuspendedStallTimeout = 30 * time.Minute

// 停滞闸留痕形态（History On / Intervention Kind——审计与 strike 2 判定锚）。
const (
	EdgeStallProbe         = "suspended-stall-probe"
	EdgeStallTimeout       = "suspended-stall-timeout"
	InterventionStallProbe = "stall-probe"
	stallProbeActor        = "system:stall-probe"
)

// suspendedStallTimeoutOf 生效停滞阈值（RunOptions 显式值>0 覆盖缺省；零值/负值=scheme
// runGovernance.stall.timeout 热读（#544——agent-cli 形态已出本闸，但 fanout join 等
// 无主形态的长子链仍受本闸——阈值须 ≥ 最长子链预算，声明面放大；再缺省）。
func (r *RunLog) suspendedStallTimeoutOf() time.Duration {
	if r.opts.SuspendedStallTimeout > 0 {
		return r.opts.SuspendedStallTimeout
	}
	if r.opts.Scheme != nil {
		if d := r.opts.Scheme.RunGovernance().SuspendedStallTimeout; d > 0 {
			return d
		}
	}
	return DefaultSuspendedStallTimeout
}

// suspendedStallGateApplies 本 run 是否进停滞闸读面（调用方持 r.mu）：挂起态、非审批闸
// 相位（人工审批窗不杀——见文件头）、终态形态排除由 Status 判据承担。
// #544：SuspendAgentCLI 不进本闸——agent-cli 节点有自己的挂起超时闸（advance.go L295，
// 阈值=scheme runGovernance.agentCli.suspendTimeout，预算放大后同步放大），且长 Codex
// 会话（gpt-6.2-sol xhigh 检出+推理 50m+ 是常态）会让 fanout 父 join 的子链在无进度行
// 阶段超 30m——兜底闸把正常在跑的子链父 run 收尸（run 2287 实证：2289 全链 InSync 收敛
// 前父被 stall 杀，repo-push 缺席）。分型闸在册的形态由各自闸收口，本闸只管无主形态。
func suspendedStallGateApplies(run *RunRecord) bool {
	if run.operatorPaused || run.Status != RunSuspended {
		return false
	}
	// The generic probe falls back to skip, then terminal failure. Both
	// decisions must stay with the plan while its evidence is outstanding.
	if run.PlanManaged() || run.SuspendWhy == SuspendAgentCLI {
		return false
	}
	return Phase(run.Phase) != AwaitingApproval
}

// stallClockResetEdges 重试行形态集：这些行只代表「又等了一轮」，不是真实进度——
// 停滞时钟不因它们重置（否则内层重试循环假活：每次 retry 刷一行就把 30m 阈值无限续期，
// 8h+ 挂起收不了口——2026-12-10 产线 31913-31917 实证）。
var stallClockResetEdges = map[string]bool{
	EdgeInnerRetry: true, EdgeOpsRetry: true, EdgeServiceRetry: true,
	EdgeAgentCLIResume: true, EdgeStallProbe: true, EdgeManualResume: true,
}

// isRealProgressLocked 该 History 行是否构成真实进度（调用方持 r.mu）：重试/探测/续行
// 形态不算；带 commit/evidence 语义的行按 On 形态白名单外一律算（保守——宁可少收口）。
func stallIsRealProgress(h HistoryRow) bool {
	return !stallClockResetEdges[h.On]
}

// suspendedStallSinceLocked 最近真实进度时刻（调用方持 r.mu）：最近非重试形态 History 行
// At（解析失败=跳过继续回溯）；全为重试行=回退 StartedAt；两者皆缺=零值（视为停滞——
// 起点缺席本身就是状态不可得的形态）。
func suspendedStallSinceLocked(run *RunRecord) time.Time {
	for i := len(run.History) - 1; i >= 0; i-- {
		if !stallIsRealProgress(run.History[i]) {
			continue
		}
		if at, err := time.Parse(time.RFC3339Nano, run.History[i].At); err == nil {
			return at
		}
	}
	return run.StartedAt
}

// suspendedStallProbedAtLocked 上次 stall-probe 介入时刻（调用方持 r.mu；无=零值）。
func suspendedStallProbedAtLocked(run *RunRecord) time.Time {
	for i := len(run.Interventions) - 1; i >= 0; i-- {
		if run.Interventions[i].Kind == InterventionStallProbe {
			if at, err := time.Parse(time.RFC3339Nano, run.Interventions[i].At); err == nil {
				return at
			}
			return time.Now() // 解析失败的介入点按「刚探过」保守处理——不立刻二次判死
		}
	}
	return time.Time{}
}

// SuspendedStallSweepTick 挂起停滞巡检轮（用户裁定兜底闸——分型闸之外的无主 suspended
// 统一收口）。每轮：停滞 run 先留 stall-probe 介入点再走 ManualResume 自动纠正（respawn
// 优先、被拒 skip；纠正留痕使进度时钟重置）；已探过仍停滞（或两动作都被拒=纠正不了）=
// 失败终态+父 join。返回本轮收口为失败终态的 run 序号。RunLog 缺席=零作用。
func (r *RunLog) SuspendedStallSweepTick() []int64 {
	if r == nil {
		return nil
	}
	failed := make([]int64, 0)
	if !lockMuBounded(&r.mu, manualResumeLockBudget) {
		return nil // 锁滞留=本轮跳过（下轮再试——诚实 Busy，不硬闯）
	}
	now := time.Now()
	threshold := r.suspendedStallTimeoutOf()
	type cand struct {
		id      int64
		probed  bool
		overdue bool // 探过且探后仍停滞超阈值
	}
	var cands []cand
	for i := range r.ring {
		run := &r.ring[i]
		if !suspendedStallGateApplies(run) {
			continue
		}
		if now.Sub(suspendedStallSinceLocked(run)) <= threshold {
			continue // 有进度反馈=实际，不碰
		}
		probedAt := suspendedStallProbedAtLocked(run)
		c := cand{id: run.Run}
		if !probedAt.IsZero() {
			c.probed = true
			c.overdue = now.Sub(probedAt) > threshold
			if !c.overdue {
				continue // 探过、纠正窗口未满——给纠正通路时间（respawn 派发是异步的）
			}
		}
		cands = append(cands, c)
	}
	r.mu.Unlock()

	for _, c := range cands {
		if c.overdue {
			if r.stallFailTerminal(c.id) {
				failed = append(failed, c.id)
			}
			continue
		}
		// strike 1：留探测介入点 + 自动纠正（respawn→skip 次序）。
		if out := r.stallProbeCorrect(c.id); !out {
			// 纠正不了（两动作均被拒，非 Busy）=失败终态。
			if r.stallFailTerminal(c.id) {
				failed = append(failed, c.id)
			}
		}
	}
	return failed
}

// stallMarkProbeLocked 留 stall-probe 介入点（调用方持 r.mu）——strike 2 判定锚与审计面。
func (r *RunLog) stallMarkProbeLocked(run *RunRecord, note string) {
	at := stampNano(time.Now())
	appendInterventionLocked(run, HumanIntervention{
		Kind: InterventionStallProbe, Phase: run.Phase, Actor: stallProbeActor,
		At: at, Decision: "停滞探测纠正",
		Content: note,
	})
	run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase,
		On: EdgeStallProbe, At: at, Actor: stallProbeActor, Note: truncateRunNote(note)})
	r.manualPersistLocked(run)
}

// stallProbeCorrect strike 1：先 respawn（真实重派），被拒再 skip（跳过等待续行）。
// 返回 true=纠正动作已受理（进度时钟重置）；false=两动作都被拒（纠正不了）。
func (r *RunLog) stallProbeCorrect(runID int64) bool {
	// 先在锁内留探测介入点（无论如何纠不纠正，探测行为本身要可见）。
	if lockMuBounded(&r.mu, manualResumeLockBudget) {
		if idx := r.indexOfRunLocked(runID); idx >= 0 {
			run := &r.ring[idx]
			if run.Status == RunSuspended && suspendedStallGateApplies(run) {
				r.stallMarkProbeLocked(run, "suspended 停滞超阈值无进度反馈——主动探测纠正（respawn→skip 次序，纠正不了=失败终态）")
			}
		}
		r.mu.Unlock()
	}
	resp := r.ManualResume(runID, "respawn", stallProbeActor, "停滞探测自动纠正")
	if resp.Applied || resp.Busy {
		return true // Busy=锁滞留未受理也未拒绝——下轮再试，不误杀
	}
	skip := r.ManualResume(runID, "skip", stallProbeActor, "停滞探测自动纠正（respawn 被拒——尝试跳过等待）")
	return skip.Applied || skip.Busy
}

// stallFailTerminal 失败终态收口（strike 2 / 纠正不了）：缺口留痕+介入点+父 join。
// run 已非挂起（纠正通路抢先续行/收口）=诚实放弃返回 false。
func (r *RunLog) stallFailTerminal(runID int64) bool {
	if !lockMuBounded(&r.mu, manualResumeLockBudget) {
		return false
	}
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		r.mu.Unlock()
		return false
	}
	run := &r.ring[idx]
	if run.operatorPaused || run.Status != RunSuspended {
		r.mu.Unlock()
		return false
	}
	at := stampNano(time.Now())
	note := fmt.Sprintf("suspended 停滞收口：超阈值无进度反馈且主动探测未能纠正（或纠正后仍停滞）——失败终态（缺口可见；阈值=%s）", r.suspendedStallTimeoutOf())
	run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase,
		On: EdgeStallTimeout, At: at, Actor: stallProbeActor, Note: truncateRunNote(note)})
	appendInterventionLocked(run, HumanIntervention{
		Kind: InterventionStallProbe, Phase: run.Phase, Actor: stallProbeActor,
		At: at, Decision: "停滞失败终态", Content: note,
	})
	landNodeVerdict(run, run.PhaseNodeOf(""), "suspended-stall-timeout", note)
	run.Status = RunFailed
	run.SuspendWhy = ""
	if r.opts.Store != nil {
		persistAppend("run 停滞失败终态", r.opts.Store.AppendRun(runToRow(*run)))
	}
	r.suspendedStallTimedOut++
	r.notifyParentLocked(run)
	r.mu.Unlock()
	return true
}
