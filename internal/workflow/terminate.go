// terminate.go —— run 人工终止面（2026-12-01 用户令「卡死/断链 run 优先停掉，保证 cored→agent
// 运行打通」）。spawn 桥断链等基础设施故障会让 service/fanout/inner 挂起 run 永久滞留（现收敛
// 面只有 AwaitingApproval 僵尸闸 24h/72h，不覆盖本类），本文件给运维一个显式、留痕、批量安全
// 的终态化口子：
//   - 只允许终态化 **suspended** run（活体 running/final 不接管——零误杀）；
//   - 终态词形=failed，SuspendWhy=terminated（不冒充人审判决词）；History 留痕 on=run-terminated；
//   - 写穿透 + notifyParentLocked（子 run 终态→父 join，fanout #6 同款——不永久卡父）。
package workflow

import "time"

// EdgeRunTerminated 人工终止轨迹行事件名（审计留痕/去重锚）。
const EdgeRunTerminated = "run-terminated"

// SuspendTerminated 终止后 SuspendWhy 留痕词（与 stale 同族——机械原因词，非人审判决）。
const SuspendTerminated = "terminated"

// TerminateDecision 单 run 终止结果（报告行）。
type TerminateDecision struct {
	Run      int64  `json:"run"`
	Workflow string `json:"workflow,omitempty"`
	Involved string `json:"involved,omitempty"`
	Applied  bool   `json:"applied"` // false=不存在/非挂起（未接管，如实报告）
	Reason   string `json:"reason,omitempty"`
}

// TerminateReport 批量终止汇总。
type TerminateReport struct {
	Requested  int                 `json:"requested"`
	Terminated int                 `json:"terminated"`
	Decisions  []TerminateDecision `json:"decisions"`
}

// TerminateRuns 批量人工终止（线程安全；只接管 suspended run——其余 keep 如实报告）。
// runs 为空=零操作（不扫面——终止是点名动作，不做面扫描防误杀）。
func (r *RunLog) TerminateRuns(now time.Time, runs []int64, reason string) TerminateReport {
	rep := TerminateReport{Requested: len(runs), Decisions: []TerminateDecision{}}
	if len(runs) == 0 {
		return rep
	}
	if reason == "" {
		reason = "运维人工终止"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	want := make(map[int64]bool, len(runs))
	for _, id := range runs {
		want[id] = true
	}
	for i := range r.ring {
		run := &r.ring[i]
		if !want[run.Run] {
			continue
		}
		delete(want, run.Run)
		d := TerminateDecision{Run: run.Run, Workflow: run.Workflow, Involved: run.Involved, Reason: reason}
		if run.Status != RunSuspended {
			d.Reason = "非挂起态（status=" + run.Status + "）不接管"
			rep.Decisions = append(rep.Decisions, d)
			continue
		}
		at := stampNano(now)
		note := reason + "（原挂起因由=" + run.SuspendWhy + "）"
		run.History = append(run.History, HistoryRow{
			From: run.Phase, To: string(Failed), On: EdgeRunTerminated, At: at, Note: note,
		})
		run.Phase = string(Failed)
		run.Status = RunFailed
		run.SuspendWhy = SuspendTerminated
		d.Applied = true
		rep.Terminated++
		rep.Decisions = append(rep.Decisions, d)
		if r.opts.Store != nil {
			persistAppend("run 人工终止", r.opts.Store.AppendRun(runToRow(*run)))
		}
		r.notifyParentLocked(run) // 子 run 终态→父 join（fanout #6 同款）
	}
	// 点名但投影面查无此 run（已回收/序号非法）——如实入报告。
	for id := range want {
		rep.Decisions = append(rep.Decisions, TerminateDecision{Run: id, Reason: "run 不在投影（已回收或非法序号）"})
	}
	return rep
}
