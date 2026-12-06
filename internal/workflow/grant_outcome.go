// grant_outcome.go —— 授权记忆结局账引擎半边（issue #293）：
//
// 实证：grant-memory 放行 50/50 全落 failed（ServiceSpawner 未挂接批量秒败期间），Check
// 只判「记住且 rv 未失效」不回看结局——必败执行链被授权记忆逐 run 自动放行，零反馈降级。
//
// 修法：授权记忆键带 outcome 账——引擎在 run 落终态（failed/converged）时，对带
// grant-remembered 轨迹行的 run 回写 RecordOutcome（幂等，见接口注记）；同 (wf,action)
// 键连续 GrantOutcomeFailureLimit 次失败 → 实现侧自动失效记忆行（Check 未命中=闸锚拒绝
// 放行=既有询问流回人审），本次回写触发失效时引擎追加 grant-outcome 轨迹行并 Escalate
// 上报（复用既有 OnEscalate 通路，escalateNote 同款锁内收集/锁外发布契约）。
//
// 成功重建：ok 回写清零连败计数；被失效的键由人工再批（Grant 通路）重建——重建后首次
// 成功即回到正常记忆语义。恢复重启后记忆可重建（GrantStore load 持久行 + 人批 upsert）。
package workflow

import "fmt"

// EdgeGrantOutcome 授权记忆结局回写/失效的轨迹行词（失效必有痕：行注记连败代次与降级词形）。
const EdgeGrantOutcome = "grant-outcome"

// grantOutcomeSweepLocked 授权记忆终态结局回写扫描（调用方持 r.mu——与其他 sweep 同点
// 同锁；advance.go 主循环尾调用）。对环内落终态（failed/converged）、带 grant-remembered
// 轨迹行且未回写过的 run 回写结局账；invalidated=true 时落 grant-outcome 轨迹行 +
// escalateNote 入队（出锁后 OnEscalate 发布）。面缺席=零翻转（零授权记忆零结局账）。
func (r *RunLog) grantOutcomeSweepLocked(escQ *[]escalateNote, touched *[]int) {
	if r.opts.Authorizations == nil {
		return
	}
	for i := range r.ring {
		run := &r.ring[i]
		if run.Status != RunFailed && run.Status != RunConverged {
			continue
		}
		if !runHistHas(run, EdgeGrantRemembered) {
			continue // 只回写 grant 放行的 run（结局账键=授权记忆，不放行的 run 无账可记）
		}
		if r.grantOutcomeSeen == nil {
			r.grantOutcomeSeen = map[int64]bool{}
		}
		if r.grantOutcomeSeen[run.Run] {
			continue // 同 run 只回写一次（幂等第二道：实现侧另有 (run,键) 去重）
		}
		r.grantOutcomeSeen[run.Run] = true
		ok := run.Status == RunConverged
		action := grantActionFor(run.Workflow, run.Type)
		invalidated := r.opts.Authorizations.RecordOutcome(run.Workflow, action, run.Run, ok)
		if invalidated {
			reason := "授权记忆连败自动失效（issue #293）：同键 " + fmt.Sprint(action) +
				" 连续 " + fmt.Sprint(grantOutcomeFailureLimit) + " 次 grant 放行落 failed——记忆行删除、" +
				"后续同键请求拒绝放行回人审 + Escalate"
			histAppend(run, run.Phase, run.Phase, EdgeGrantOutcome)
			last := &run.History[len(run.History)-1]
			last.Actor = "grant-memory"
			last.Note = reason
			*escQ = append(*escQ, escalateNote{run: *run, reason: reason,
				target: run.OnFailed.EscalateTarget(), notify: run.OnEscalate.Notify})
			*touched = append(*touched, i) // 轨迹行随写穿透落账
		}
	}
}

// runHistHas run 轨迹行词查询（调用方持 r.mu）。
func runHistHas(run *RunRecord, on string) bool {
	for _, h := range run.History {
		if h.On == on {
			return true
		}
	}
	return false
}

// grantOutcomeFailureLimit 引擎侧连败阈值词形（记账阈值权威在 GrantStore.GrantOutcomeFailureLimit
// ——引擎只回写结局不判阈值；此值仅用于轨迹行注记词形，两处需一致）。
const grantOutcomeFailureLimit = 2
