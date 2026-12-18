// manual_control.go —— run 人工介入控制内核（issue #278：手动继续/重派节点 + 修改下一步入参）。
//
// 纪律（对齐 #276 人工介入一等留痕与既有写面）：
//   - 手动继续/重派全部走既有引擎通路落迁移——skip=显式放行信号（status 翻 running，
//     下轮 Advance 按声明表续行，不旁路状态机不即兴越迁）；respawn=同节点再发一次
//     spawn（复用既有超时重派同款 retry 形态/幂等键/收口旧会话投影语义）。
//   - 审批闸挂起（AwaitingApproval）不在此放行——批准/驳回必须走既有 ApprovalGranted/
//     ApprovalRejected 事件通路（ResumeSignal 查声明表落迁移），console 已有入口。
//   - 每次动作落 history 行（on=manual-resume / manual-plan-edit，Actor+Note=操作主体+时间）
//   - HumanIntervention 一等介入点（kind=manual-resume|manual-respawn|manual-plan-edit，
//     旧值→新值随 Content 写入）——可从 #276 已决记录/介入点 tab 过滤出人工介入全集。
package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// 人工介入动作词表（#278——与前端 run 视图/console api 共享同一词表）。
const (
	// InterventionManualResume 手动继续（跳过等待、按 advance 续行）介入点。
	InterventionManualResume = "manual-resume"
	// InterventionManualRespawn 手动重派本节点 session 介入点。
	InterventionManualRespawn = "manual-respawn"
	// InterventionAutoRespawn spawn 超时无回执的自动 respawn 介入点（issue #413 第 3 项——
	// 形态沿用 manual-respawn 的 respawn 语义：同节点再发一次 spawn；引擎自动动作，
	// Actor=workflow-engine，与人工介入点同 tab 可过滤可复盘）。
	InterventionAutoRespawn = "auto-respawn"
	// InterventionManualPlanEdit 修改下一步介入点（编辑计划项/入参，旧值→新值随行）。
	InterventionManualPlanEdit = "manual-plan-edit"
	// EdgeManualResume 手动继续在 run.history 中的边词（issue 验收判据：on=manual-resume 行）。
	EdgeManualResume = "manual-resume"
	// EdgeManualPlanEdit 修改下一步在 run.history 中的边词。
	EdgeManualPlanEdit = "manual-plan-edit"
)

// ManualOutcome 一次人工介入动作的受理结果（Applied=false 时 Reason=零作用原因——缺口可见不静默）。
type ManualOutcome struct {
	Run     int64  `json:"run"`
	Action  string `json:"action"`
	Applied bool   `json:"applied"`
	Reason  string `json:"reason,omitempty"`
	// Busy=true：引擎 run 锁被写路径长期持有，动作未受理也未拒绝（issue #420 追加实证——
	// run 30341 suspended 80min+ 时 POST manual-resume 挂死 10s+：r.mu 被滞留写路径占住，
	// Lock 无界等待把 HTTP handler 拖死）。快返回形态：调用方按 Reason 诚实转述可重试。
	Busy bool `json:"busy,omitempty"`
}

// manualResumeLockBudget ManualResume 进锁预算（issue #420：人工控制面必须快返回——引擎
// 写路径滞留时 Lock 无界等待会把 handler 挂死；超预算=Busy 诚实回执，不受理不拒绝）。
const manualResumeLockBudget = 800 * time.Millisecond

// lockMuBounded 有界进锁（TryLock 轮询——sync.Mutex 无带超时 Lock）。false=预算内未得锁。
func lockMuBounded(mu interface{ TryLock() bool }, budget time.Duration) bool {
	deadline := time.Now().Add(budget)
	for {
		if mu.TryLock() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// nodeOverrideOf 当前相位的入参覆盖（空=无覆盖零翻转）。
func (run *RunRecord) nodeOverrideOf(phase string) string {
	if run == nil || len(run.NodeParams) == 0 {
		return ""
	}
	return run.NodeParams[phase]
}

// mergeNodeOverride 把人工入参覆盖合入节点投影（JSON 对象浅合并——人改字段覆盖声明静态
// params，其余字段原样保留；不可解析=原样透传并在返回值标注，不静默丢弃）。
func mergeNodeOverride(node NodeView, override string) (NodeView, bool) {
	if override == "" {
		return node, true
	}
	var m map[string]any
	if json.Unmarshal([]byte(override), &m) != nil || m == nil {
		return node, false
	}
	if node.Params == nil {
		node.Params = map[string]any{}
	}
	for k, v := range m {
		node.Params[k] = v
	}
	return node, true
}

// Only an unchanged, unacknowledged spawn loaded from storage can be recovered.
// The operator must check the remote worker before requesting another attempt.
func (run *RunRecord) unacknowledgedCLI() string {
	if run.Status != RunSuspended || run.SuspendWhy != SuspendAgentCLI || run.SessionID != "" || len(run.History) == 0 {
		return ""
	}
	h := run.History[len(run.History)-1]
	if h.On != EdgeAgentCLISpawn || h.To != run.Phase || h.SessionID != "" {
		return ""
	}
	return h.At
}

// ManualResume run 人工介入动作入口（issue #278）：action="skip"（跳过等待、按 advance
// 续行）/ "respawn"（重派本节点 session——同节点再发一次 spawn）。actor/note 随留痕写入。
// 返回受理结果。
func (r *RunLog) ManualResume(runID int64, action, actor, note string) ManualOutcome {
	out := ManualOutcome{Run: runID, Action: action}
	if r == nil || runID <= 0 {
		out.Reason = "run 序号缺席"
		return out
	}
	if action != "skip" && action != "respawn" && action != "recover-detached" {
		out.Reason = fmt.Sprintf("未知动作 %q（期望 skip|respawn|recover-detached）", action)
		return out
	}
	if action == "recover-detached" && (strings.TrimSpace(actor) == "" || strings.TrimSpace(note) == "") {
		out.Reason = "恢复前请核验旧执行已退出，并记录核验结果"
		return out
	}
	if actor == "" {
		actor = "console-operator"
	}
	if !lockMuBounded(&r.mu, manualResumeLockBudget) {
		// issue #420：run 锁被写路径滞留占住（Lock 无界等待=prod 实证 handler 挂死 10s+）。
		// 诚实 Busy 回执快返回——动作既未受理也未拒绝，锁释放后重试即可受理。
		out.Reason = fmt.Sprintf("引擎 run 锁忙（超过 %s 未得锁——写路径滞留；动作未受理，稍后重试）", manualResumeLockBudget)
		out.Busy = true
		return out
	}
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		r.mu.Unlock()
		out.Reason = "run 不在内存环（已终态/被挤出——挂起 run 恒在环内）"
		return out
	}
	run := &r.ring[idx]
	if run.Status != RunSuspended {
		r.mu.Unlock()
		out.Reason = fmt.Sprintf("run 非挂起态（status=%s phase=%s）——手动继续只作用挂起 run", run.Status, run.Phase)
		return out
	}
	if Phase(run.Phase) == AwaitingApproval {
		r.mu.Unlock()
		out.Reason = "审批闸挂起——批准/驳回必须走 ApprovalGranted/ApprovalRejected 事件通路（POST interventions approval-granted），不旁路引擎状态机"
		return out
	}
	var sp *spawnReq
	switch action {
	case "skip":
		if run.SuspendWhy == SuspendEscalate && Phase(run.Phase) == Paused {
			if actor == stallProbeActor && len(run.SubRuns) == 0 {
				if node, ok := nodeOfPhase(run.Nodes, run.Retry.PausedFrom); ok && node.Unit == "workflow" {
					out.Reason = "必需的子工作流尚未启动，停滞探测不能跳过它"
					break
				}
			}
			// escalate-pause 挂起：走既有 EscalateResume 通路（前置态不符=拒绝并如实回执）。
			if r.escalateResumeLocked(runID) {
				r.manualResumeTrailLocked(run, "skip", actor, note, "escalate-pause 恢复（EscalateResume 通路）")
				out.Applied = true
				break
			}
			out.Reason = "escalate-pause 恢复被拒（前置态不符）"
			break
		}
		if run.SuspendWhy == SuspendFanout {
			// 派发 join 挂起：skip=按既有 join 补扫判据复核（全子 run 终态才续行）。
			// 子流程未终态=拒绝。
			if r.fanoutJoinBackstopLocked(run) {
				r.manualResumeTrailLocked(run, "skip", actor, note, "所有子任务均已结束，继续执行")
				out.Applied = true
			} else {
				out.Reason = "仍有子任务没有结束，请先打开对应的子任务处理"
			}
			break
		}
		histAppend(run, run.Phase, run.Phase, EdgeManualResume)
		last := &run.History[len(run.History)-1]
		last.Actor = actor
		last.Note = truncateRunNote(manualResumeNote(actor, note, "跳过等待——按声明表 advance 续行"))
		appendInterventionLocked(run, HumanIntervention{
			Kind:     InterventionManualResume,
			Phase:    run.Phase,
			Actor:    actor,
			At:       last.At,
			Decision: "手动继续（跳过等待）",
			Content:  manualResumeNote(actor, note, "跳过等待——按声明表 advance 续行"),
		})
		run.Status = RunRunning
		run.SuspendWhy = ""
		r.manualPersistLocked(run)
		out.Applied = true
	case "respawn", "recover-detached":
		recoverDetached := action == "recover-detached"
		if recoverDetached {
			if run.restoredCLISpawn == "" || run.unacknowledgedCLI() != run.restoredCLISpawn {
				out.Reason = "仅可恢复重启前派发且仍无会话和回执的 CLI 节点"
				break
			}
			note = "recover-detached " + run.restoredCLISpawn + " " + note
		}
		sp2, reason := r.manualRespawnLocked(run, actor, note, recoverDetached)
		if sp2 == nil {
			out.Reason = reason
			break
		}
		sp = sp2
		out.Applied = true
	}
	r.mu.Unlock()
	if sp != nil {
		// heal-413 修复：派发 goroutine 异步——respawn 通路此前在 HTTP handler goroutine
		// 同步调 dispatchSpawnReq，桥内阻塞（等会话/等锁）会把请求挂死（prod 实证 run 30200
		// POST manual-resume {"action":"respawn"} curl 15s 无响应 HTTP 000，同机 /v1/version
		// 秒回）。动作受理（留痕+状态落环）已完成，派发异步执行——handler 必须快返回；
		// panic 屏蔽不崩引擎（实现侧 trace 自记，回执失败态留挂起）。
		go func(sp spawnReq) {
			defer func() { _ = recover() }()
			r.dispatchSpawnReq(sp)
		}(*sp)
	}
	return out
}

// manualRespawnLocked 重派本节点（调用方持 r.mu）：按挂起原因定位本相位节点投影，再发一次
// spawn（service/inner 走 retry 形态=实现侧先收口旧死会话投影防单飞 dedup；人工入参覆盖
// 合入节点 Params 随载荷进重派）。返回派发请求；nil+原因=不重派（缺口可见）。
func (r *RunLog) manualRespawnLocked(run *RunRecord, actor, note string, recoverDetached bool) (*spawnReq, string) {
	if run.SuspendWhy == SuspendEscalate && Phase(run.Phase) == Paused && len(run.SubRuns) == 0 {
		phase := run.Retry.PausedFrom
		if node, ok := nodeOfPhase(run.Nodes, phase); ok && r.subRunNode(node) {
			histAppend(run, run.Phase, phase, "escalate-resume")
			run.Phase = phase
			run.SuspendWhy = SuspendFanout
			run.Retry.PausedFrom = ""
			run.Retry.EscalatePending = ""
		}
	}
	override := run.nodeOverrideOf(run.Phase)
	mk := func(kind string, node NodeView) *spawnReq {
		histAppend(run, run.Phase, run.Phase, EdgeManualResume)
		last := &run.History[len(run.History)-1]
		last.Actor = actor
		last.Note = truncateRunNote(manualResumeNote(actor, note, "重派本节点 session（node="+node.Name+"，同节点再发一次 spawn）"))
		appendInterventionLocked(run, HumanIntervention{
			Kind:     InterventionManualRespawn,
			Node:     node.Name,
			Phase:    run.Phase,
			Actor:    actor,
			At:       last.At,
			Decision: "手动重派节点",
			Content:  manualResumeNote(actor, note, "重派 "+node.Name+"（人工入参覆盖随载荷）"),
		})
		r.manualPersistLocked(run)
		return &spawnReq{kind: kind, run: *run, node: node, retry: true}
	}
	why := run.SuspendWhy
	switch why {
	case SuspendService:
		node, ok := serviceNodeOf(run.Nodes, run.Phase)
		if !ok {
			return nil, fmt.Sprintf("相位 %q 无 service 节点投影——重派无从落点", run.Phase)
		}
		node, _ = mergeNodeOverride(node, override)
		return mk(spawnKindService, node), ""
	case SuspendInner:
		node, ok := innerNodeOf(run.Nodes, run.Phase)
		if !ok {
			return nil, fmt.Sprintf("相位 %q 无 inner 节点投影——重派无从落点", run.Phase)
		}
		node, _ = mergeNodeOverride(node, override)
		return mk(spawnKindInner, node), ""
	case SuspendOps:
		node, ok := opsNodeOf(run.Nodes, run.Phase)
		if !ok {
			return nil, fmt.Sprintf("相位 %q 无 connectops 节点投影——重派无从落点", run.Phase)
		}
		node, _ = mergeNodeOverride(node, override)
		return mk(spawnKindOps, node), ""
	case SuspendNodeExecute:
		node, ok := nodeExecuteNodeOf(run.Nodes, run.Phase)
		if !ok {
			return nil, fmt.Sprintf("相位 %q 无 nodeExecute 节点投影——重派无从落点", run.Phase)
		}
		node, _ = mergeNodeOverride(node, override)
		return mk(spawnKindNodeExecute, node), ""
	case SuspendAgentCLI:
		node, ok := agentCLINodeOf(run.Nodes, run.Phase)
		if !ok || r.agentCLISpawner(node) == nil {
			return nil, "当前阶段没有可重新派发的 CLI Agent"
		}
		if !recoverDetached && !agentCLIAttemptFailed(run.History, run.Phase) {
			return nil, "当前 CLI Agent 会话尚未返回失败回执"
		}
		node, _ = mergeNodeOverride(node, override)
		run.restoredCLISpawn = ""
		histAppend(run, run.Phase, run.Phase, EdgeAgentCLISpawn)
		return mk(spawnKindAgentCLI, node), ""
	case SuspendPlan:
		if r.opts.PlanSessions == nil {
			return nil, "plan session 面未挂接（PlanSessions 缺席）——重派无从落点"
		}
		node, ok := planNodeOf(run.Nodes, run.Phase)
		if !ok {
			return nil, fmt.Sprintf("相位 %q 无 plan 节点投影——重派无从落点", run.Phase)
		}
		return mk(spawnKindPlan, node), ""
	case SuspendFanout:
		// 派发重派只对「fanout-spawn 已落而零子 run 入库」的缺口代次开放（#294 同窗口）——
		// 子流程已在册时重派会重复执行（launcher 按 key 去重兜不住同轮新代），显式拒绝。
		if len(run.SubRuns) > 0 {
			return nil, fmt.Sprintf("已派发 %d 个子任务，请在各子任务中查看进度或重试", len(run.SubRuns))
		}
		node, ok := nodeOfPhase(run.Nodes, run.Phase)
		if !ok || !r.subRunNode(node) {
			return nil, fmt.Sprintf("当前阶段 %q 没有可重新派发的子任务", run.Phase)
		}
		histAppend(run, run.Phase, run.Phase, EdgeManualResume)
		last := &run.History[len(run.History)-1]
		last.Actor = actor
		last.Note = truncateRunNote(manualResumeNote(actor, note, "上次未能创建子任务，已请求重新派发"))
		appendInterventionLocked(run, HumanIntervention{
			Kind: InterventionManualRespawn, Node: node.Name, Phase: run.Phase,
			Actor: actor, At: last.At, Decision: "重新派发子任务",
			Content: manualResumeNote(actor, note, "上次未能创建子任务，已请求重新派发"),
		})
		r.manualPersistLocked(run)
		return &spawnReq{kind: subRunKind(node), run: *run, node: node}, ""
	}
	return nil, fmt.Sprintf("挂起原因 %q 不支持重派", why)
}

// manualResumeNote 留痕注记形态（主体+时间+说明——issue 验收：note=操作主体+时间可溯）。
func manualResumeNote(actor, note, what string) string {
	at := time.Now().UTC().Format("2006-01-02 15:04:05Z")
	s := what + "（by " + actor + " @ " + at + "）"
	if note != "" {
		s += "：" + note
	}
	return s
}

// manualResumeTrailLocked escalate/fanout skip 场景的留痕补笔（迁移行已由既有通路落——
// 本笔只补介入点+写穿透，不重复落迁移行）。
func (r *RunLog) manualResumeTrailLocked(run *RunRecord, _, actor, note, what string) {
	appendInterventionLocked(run, HumanIntervention{
		Kind: InterventionManualResume, Phase: run.Phase, Actor: actor,
		At:       stampNano(time.Now()),
		Decision: "手动继续（" + what + "）",
		Content:  manualResumeNote(actor, note, what),
	})
	run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase,
		On: EdgeManualResume, At: stampNano(time.Now()), Actor: actor,
		Note: truncateRunNote(manualResumeNote(actor, note, what))})
	r.manualPersistLocked(run)
}

// manualPersistLocked 写穿透（调用方持 r.mu；Store 缺席=零翻转）。
func (r *RunLog) manualPersistLocked(run *RunRecord) {
	if r.opts.Store != nil {
		persistAppend("run 人工介入", r.opts.Store.AppendRun(runToRow(*run)))
	}
}

// SetNodeParams 修改下一步入参（issue #278 B：替换下一节点入参——nodeExecute 参数/service
// briefing 附加字段）。paramsJSON=该相位入参 JSON 对象原文；编辑留痕（旧值→新值）落介入点
// + history 行。返回 (旧值, 新值, 是否受理)。
func (r *RunLog) SetNodeParams(runID int64, phase, paramsJSON, actor, note string) (string, string, bool) {
	if r == nil || runID <= 0 || phase == "" {
		return "", "", false
	}
	if actor == "" {
		actor = "console-operator"
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, []byte(paramsJSON)); err != nil {
		return "", "", false // 不可解析=拒绝（坏载荷不静默入库）
	}
	newVal := buf.String()
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		return "", "", false
	}
	run := &r.ring[idx]
	oldVal := run.NodeParams[phase]
	if run.NodeParams == nil {
		run.NodeParams = map[string]string{}
	}
	run.NodeParams[phase] = newVal
	at := stampNano(time.Now())
	diff := "入参替换 phase=" + phase + "：" + diffWords(oldVal, newVal)
	if note != "" {
		diff += "（" + note + "）"
	}
	run.History = append(run.History, HistoryRow{From: run.Phase, To: run.Phase,
		On: EdgeManualPlanEdit, At: at, Actor: actor, Note: truncateRunNote(diff)})
	appendInterventionLocked(run, HumanIntervention{
		Kind: InterventionManualPlanEdit, Phase: phase, Actor: actor, At: at,
		Decision: "修改下一步入参", Content: diff,
	})
	r.manualPersistLocked(run)
	return oldVal, newVal, true
}

// NodeParamsOf 读指定 run 的入参覆盖投影（查询面/前端回显用；run 不在环=零值）。
func (r *RunLog) NodeParamsOf(runID int64) map[string]string {
	if r == nil || runID <= 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		return nil
	}
	out := map[string]string{}
	for k, v := range r.ring[idx].NodeParams {
		out[k] = v
	}
	return out
}

// diffWords 旧值→新值摘要（留痕 Content 形态——全文随行，不摘要丢字段）。
func diffWords(oldVal, newVal string) string {
	if oldVal == "" {
		return "无 → " + newVal
	}
	return oldVal + " → " + newVal
}

// sortedKeys 稳定形态（留痕/回显排序）。
func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
