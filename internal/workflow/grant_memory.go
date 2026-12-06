// grant_memory.go —— approval-gate 授权记忆接线（T-SEC-01b，SEC-01 消费半边）。
//
// SEC-01（commit b808aff）已落 GrantStore（internal/apiserver/authorization_grant.go：
// Check/Grant/Revoke，key=(workflow,action)，rv 漂移=stale 自动失效）与服务端 API；本件把
// 判定半边接进审批闸：到达闸锚需人审判断时先查授权记忆——remembered=已授权放行（history
// 行 grant-remembered，不挂起不弹卡）；未记住/已失效/出错=既有询问流（挂起等人）零翻转；
// 人工批准回调（ResumeSignal resume）落 Grant 记账（rv 变更后重批=本通路刷新）。
//
// 解耦：internal/workflow 不 import apiserver——AuthorizationChecker 最小接口（本包声明，
// cored 装配层用 apiserver.GrantStore 适配实现注入 RunOptions.Authorizations）。nil=面缺席
// =零授权记忆（每次都问——既有行为面零翻转，基线保护）。
//
// spec 声明：approvalPolicy.firstGrantMemory ?bool (=true)——声明 false=该 workflow 关闭
// 授权记忆（每次询问）；声明缺席=缺省 true（记忆是安全便利不是安全降级：rv 变更/revoke
// 自动失效，语义由 GrantStore 承担）。
//
// action 词形（操作语义键——沿用 run.Type 既有触发词形，不发明新枚举）：
//
//	workflow.trigger:<type 小写>   （type 缺席=workflow.trigger）
package workflow

import (
	"strings"
)

// EdgeGrantRemembered 授权记忆放行的轨迹行词（run history on=——可见性锚：放行必有痕）。
const EdgeGrantRemembered = "grant-remembered"

// AuthorizationChecker 授权记忆查询/记账面（SEC-01 GrantStore 的引擎侧最小契约——cored
// 装配层用 apiserver.GrantStore 适配；nil=面缺席=零授权记忆）。rv 漂移=stale 自动失效、
// 人工 revoke 失效语义由实现侧承担（引擎只消费 remembered 布尔）。
type AuthorizationChecker interface {
	// Check 同 (workflow, action) 键记忆查询：remembered=命中且未失效（rv 一致）；
	// stale=曾授权但对象已改版（rv 漂移——调用方可留痕）；err=查询面缺口（保守=视为未记住）。
	Check(workflow, action string, workflowRv int64) (remembered bool, stale bool, err error)
	// Grant 记一笔授权（upsert：同键重授=刷新 rv——rv 变更后的再授权即本通路）。
	Grant(workflow, action string, workflowRv int64, by string)
	// RecordOutcome 授权记忆结局账回写（issue #293）：grant 放行的 run 落终态时回写——
	// ok=converged/succeeded，!ok=failed。实现侧按连败阈值自动失效记忆行（同 (wf,action)
	// 键连续 GrantOutcomeFailureLimit 次失败）；invalidated=true=本次回写触发失效（引擎
	// 据此 Escalate 回人审）。幂等：同 (run,键) 重复回写零计数（终态回写可重放）。
	RecordOutcome(workflow, action string, runID int64, ok bool) (invalidated bool)
}

// GrantActionFor 授权记忆 action 语义键（T-SEC-01b）：审批闸门的授权对象=该 run 的触发
// 操作词形——沿用 run.Type 既有触发词形小写（不发明新枚举）；type 缺席=workflow.trigger 兜底。
func GrantActionFor(run RunRecord) string { return grantActionFor(run.Workflow, run.Type) }

// grantReq 授权记账中转（锁内收集、出锁 Grant——实现侧可走文件 IO 不持 run 锁）。
type grantReq struct {
	wf     string
	action string
}

// firstGrantMemoryEnabled 生效授权记忆开关（表驱动：spec.approval.firstGrantMemory →
// 缺省 true 钳定；nil 解析面缺席同缺省——判定面零即兴，开关是声明数据不是运行时状态）。
func firstGrantMemoryEnabled(policy ApprovalPolicy) bool {
	return policy.FirstGrantMemory == nil || *policy.FirstGrantMemory
}

// grantRememberedLocked 闸锚授权记忆判定（调用方持 r.mu——派发锁内路径，Check 实现须
// 非阻塞/内存账）。面缺席 / 声明关闭 / 查询出错 / 未记住 → false（既有询问流）。
// runType=触发类型词形（action 语义键半边）；policy=run 快照的审批策略（开关声明）。
func (r *RunLog) grantRememberedLocked(wf, runType string, policy ApprovalPolicy) bool {
	if r.opts.Authorizations == nil || !firstGrantMemoryEnabled(policy) {
		return false
	}
	remembered, _, err := r.opts.Authorizations.Check(wf, grantActionFor(wf, runType), 0)
	if err != nil || !remembered {
		return false // 查询缺口=保守视为未记住（既有询问流，不静默放行）
	}
	return true
}

// grantActionFor action 语义键（run.Type 既有触发词形小写；type 缺席=workflow.trigger 兜底）。
func grantActionFor(wf, runType string) string {
	t := strings.ToLower(strings.TrimSpace(runType))
	if t == "" {
		return "workflow.trigger"
	}
	return "workflow.trigger:" + t
}

// grantRememberHist 授权记忆放行轨迹行（放行必有痕——不静默：批准者词形=grant-memory）。
func grantRememberHist(run *RunRecord, action string) {
	note := "授权记忆放行（" + action + "——rv 一致未失效；批准者=grant-memory）"
	histAppend(run, run.Phase, run.Phase, EdgeGrantRemembered)
	last := &run.History[len(run.History)-1]
	last.Actor = "grant-memory"
	last.Note = note
	appendInterventionLocked(run, HumanIntervention{
		Kind:     InterventionGrantRemembered,
		Phase:    run.Phase,
		Actor:    "grant-memory",
		At:       last.At,
		Decision: "授权记忆放行",
		Content:  note,
	})
}
