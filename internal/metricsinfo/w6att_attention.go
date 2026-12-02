// w6att_attention.go —— issue #92 关注报告终态噪声治理（读侧投影，可插拔）：
// 把「run 时间轴超阈值 → attention 理由」的判定从 apiserver 的 runsPayload 里独立成
// 纯函数投影——**终态 run 一律不产 attention 理由**（历史相位 dwell 仍留在 timing 面
// 做回顾，但不上榜），只有真在途且超阈值（悬挂 > 30min / 单相位 > 15min）才产理由。
//
// 边界声明：本文件不修改 apiserver/routes_workflow.go（文件互斥表归 A 行）——只提供
// 被接线的判定面；接线点见文件末注释。投影口径与既有 runTimeMetrics 同源：同样的
// history 时间戳解析、同样的「记在退出相位 h.from 名下 / 同名累计 / 在途补当前段」，
// 只多一层终态短路与证据留痕，不擅自放宽或收紧阈值。
package metricsinfo

import (
	"fmt"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// 关注阈值（与 apiserver #31 既有阈值同口径；声明在投影面便于测试锚定）。
const (
	AttentionSuspendAfter = 30 * time.Minute
	AttentionPhaseAfter   = 15 * time.Minute
)

// TerminalRunStatus run 终态词形（引擎词汇 failed/converged + 恢复面兼容别名 +
// 需求点名的 cancelled 拼写；其余=在途）。终态 run 早已结束，不可能还「停留」在某
// 相位等待处置——关注投影必须短路。
func TerminalRunStatus(st string) bool {
	switch st {
	case workflow.RunFailed, workflow.RunConverged,
		"done", "ok", "success", "canceled", "cancelled":
		return true
	}
	return false
}

// RunAttention 一条在途 run 关注项。终态 run 不产本项；failed 的批次聚合项
// 由 AttentionReport 单独承载（不带 run 序号，避免伪装成在途 run）。
type RunAttention struct {
	Run      int64
	Workflow string
	Status   string   // 关注时 run 的真实 status（证据面：不靠理由文本猜）
	Phase    string   // 关注时 run 的真实 phase
	Reasons  []string // 超阈值理由（含 status 与证据）
	Evidence []string // 证据行（末次迁移/悬挂起点/相位——全部来自 run 事实）
}

// Payload 关注报告行投影（保留 runsPayload attention 行的 run/workflow/reasons
// 三键兼容既有前端；status/phase/evidence 为 #92 新增证据键）。
func (a RunAttention) Payload() map[string]any {
	return map[string]any{
		"run": a.Run, "workflow": a.Workflow, "status": a.Status,
		"phase": a.Phase, "reasons": a.Reasons, "evidence": a.Evidence,
	}
}

// AttentionOptions 批次投影选项。缺省（零值）=终态完全零 attention；
// AggregateFailed=true 时把 failed 终态聚合成单条「本批失败 N」摘要（仍不逐条上榜）。
type AttentionOptions struct {
	AggregateFailed bool
}

// AttentionReport 批次关注报告。InFlight/Archived 区分计数让调用方可自证报告
// 是否被历史噪声污染（issue #92 需求 4：「在途关注 N / 终态归档 M」）。
type AttentionReport struct {
	Items         []RunAttention
	InFlightCount int // 在途且超阈值上榜的 run 数
	ArchivedCount int // 终态归档 run 数（不产逐 run attention）
	FailedCount   int // 其中 failed 数（供聚合摘要与 facts 使用）
}

// Attention 关注项载荷数组（可直接塞进载荷的 attention 键）。
func (r AttentionReport) Attention() []map[string]any {
	out := make([]map[string]any, 0, len(r.Items))
	for _, it := range r.Items {
		out = append(out, it.Payload())
	}
	return out
}

// RunAttentionReasons 单 run 关注理由（终态短路=零理由）：
//   - 终态（failed/converged/done/ok/success/canceled/cancelled）恒 nil；
//   - 在途按 history 累计相位 dwell，超 AttentionPhaseAfter 一条；
//   - status=suspended 且悬挂超 AttentionSuspendAfter 再一条；
//   - 时间源缺席（无有效 history 且 StartedAt 零值）=诚实空，不伪造耗时。
//
// 每条理由随行 status 与证据（末次迁移时刻/悬挂起点/相位名），不再出现「理由存在
// 但不上榜」的半吊子状态。
func RunAttentionReasons(r workflow.RunRecord, now time.Time) []string {
	if TerminalRunStatus(r.Status) {
		return nil // #92 核心：终态 run 不产理由（历史 dwell 仍在 timing 面可读）
	}
	var last time.Time
	for _, h := range r.History {
		t, err := time.Parse(time.RFC3339Nano, h.At)
		if err != nil || t.IsZero() {
			continue // 坏时间戳不冒充迁移点
		}
		last = t
	}
	phaseDwell, phaseEvidence := phaseDwellRows(r, now, last)
	reasons := make([]string, 0, 2)
	for _, d := range phaseDwell {
		reasons = append(reasons, fmt.Sprintf(
			"相位 %s 停留 %s（阈值 %s；status=%s；证据=末次迁移 %s，当前相位 %s）",
			d.phase, d.d.String(), AttentionPhaseAfter, r.Status, phaseEvidence[d.phase], r.Phase,
		))
	}
	if r.Status == workflow.RunSuspended {
		// #246 挂死锚与 runs 读面同源（lastSuspendedAt/hungMinutes）：进入当前挂起态的
		// history 时刻，history 无有效时间源=unknown。绝不退 StartedAt——旧 timer run 的
		// startedAt 可能为零值或远早于挂起，会把「悬挂多久」算成天文数字。
		since := workflow.LastSuspendedAt(r)
		if !since.IsZero() && now.After(since) {
			d := now.Sub(since)
			if d > AttentionSuspendAfter {
				reasons = append(reasons, fmt.Sprintf(
					"悬挂 %s（阈值 %s；status=%s；证据=悬挂起点 %s，相位 %s）",
					d.String(), AttentionSuspendAfter, r.Status,
					since.UTC().Format(time.RFC3339Nano), r.Phase,
				))
			}
		}
	}
	if len(reasons) == 0 {
		return nil
	}
	return reasons
}

// ProjectRunAttention 单 run 投影（无超阈值理由=nil；终态恒 nil）。
func ProjectRunAttention(r workflow.RunRecord, now time.Time) *RunAttention {
	reasons := RunAttentionReasons(r, now)
	if len(reasons) == 0 {
		return nil
	}
	return &RunAttention{
		Run: r.Run, Workflow: r.Workflow, Status: r.Status, Phase: r.Phase,
		Reasons: reasons, Evidence: attentionEvidence(r, now),
	}
}

// ProjectBatchAttention 批次投影：逐 run 判在途/终态，在途超阈值才进 Items；
// failed 只计 FailedCount，AggregateFailed=true 时收敛为单条批次摘要而非 N 条噪声。
func ProjectBatchAttention(runs []workflow.RunRecord, now time.Time, opts AttentionOptions) AttentionReport {
	out := AttentionReport{Items: []RunAttention{}}
	for _, r := range runs {
		if TerminalRunStatus(r.Status) {
			out.ArchivedCount++
			if r.Status == workflow.RunFailed {
				out.FailedCount++
			}
			continue
		}
		item := ProjectRunAttention(r, now)
		if item == nil {
			continue
		}
		out.Items = append(out.Items, *item)
		out.InFlightCount++
	}
	if opts.AggregateFailed && out.FailedCount > 0 {
		out.Items = append(out.Items, RunAttention{
			Workflow: "batch",
			Status:   workflow.RunFailed,
			Reasons: []string{fmt.Sprintf(
				"本批失败 %d（终态归档；status=%s；证据=failed run 计数 %d，不逐条 attention）",
				out.FailedCount, workflow.RunFailed, out.FailedCount,
			)},
			Evidence: []string{fmt.Sprintf("failedRunCount=%d", out.FailedCount)},
		})
	}
	return out
}

// timedDwell 单相位超阈值停留（内部判定载体）。
type timedDwell struct {
	phase string
	d     time.Duration
}

// phaseDwellRows 与 runTimeMetrics 同口径的相位停留累计：每段=本次迁移−上一时刻，
// 记在退出相位 h.from 名下（空则 h.to）；在途再补当前相位至今一段，同名累计。
// 返回超阈值段与「相位→末次迁移证据」映射。
func phaseDwellRows(r workflow.RunRecord, now time.Time, last time.Time) ([]timedDwell, map[string]string) {
	var proof string
	if !last.IsZero() {
		proof = last.UTC().Format(time.RFC3339Nano)
	} else if !r.StartedAt.IsZero() {
		proof = r.StartedAt.UTC().Format(time.RFC3339Nano)
	} else {
		proof = "时间源缺席"
	}
	type row struct {
		at       time.Time
		from, to string
	}
	rows := make([]row, 0, len(r.History))
	for _, h := range r.History {
		t, err := time.Parse(time.RFC3339Nano, h.At)
		if err != nil || t.IsZero() {
			continue
		}
		rows = append(rows, row{t, h.From, h.To})
	}
	order := []string{}
	sum := map[string]time.Duration{}
	add := func(ph string, d time.Duration) {
		if ph == "" || d <= 0 {
			return
		}
		if _, ok := sum[ph]; !ok {
			order = append(order, ph)
		}
		sum[ph] += d
	}
	prev := r.StartedAt
	if prev.IsZero() && len(rows) > 0 {
		prev = rows[0].at
	}
	for _, tr := range rows {
		if !prev.IsZero() && tr.at.After(prev) {
			ph := tr.from
			if ph == "" {
				ph = tr.to
			}
			add(ph, tr.at.Sub(prev))
		}
		prev = tr.at
	}
	if !prev.IsZero() && now.After(prev) {
		add(r.Phase, now.Sub(prev))
	}
	out := make([]timedDwell, 0, len(order))
	evidence := make(map[string]string, len(order))
	for _, ph := range order {
		if sum[ph] > AttentionPhaseAfter {
			out = append(out, timedDwell{ph, sum[ph]})
			evidence[ph] = proof // 该相位 dwell 段的观测锚（末次迁移/起始时刻）
		}
	}
	return out, evidence
}

// attentionEvidence 关注项证据行（全部来自 run 事实——不编造）：末次迁移/起始时刻、
// 当前相位、挂起起点（仅 suspended）。
func attentionEvidence(r workflow.RunRecord, now time.Time) []string {
	var last time.Time
	for _, h := range r.History {
		t, err := time.Parse(time.RFC3339Nano, h.At)
		if err != nil || t.IsZero() {
			continue
		}
		last = t
	}
	anchor := last
	label := "末次迁移"
	if anchor.IsZero() {
		// #246 退化口径与 startedAtSource 同源：record→history 最早有效轨迹→unknown，
		// 不把零值 startedAt 渲染成 0001-01-01 冒充证据。
		if started, src := workflow.EffectiveStartedAt(r); !started.IsZero() {
			anchor = started
			label = "起始时刻(" + src + ")"
		}
	}
	out := []string{"相位=" + r.Phase}
	if anchor.IsZero() {
		out = append(out, "时间源缺席")
	} else {
		out = append(out, label+"="+anchor.UTC().Format(time.RFC3339Nano))
	}
	if r.Status == workflow.RunSuspended {
		out = append(out, "status="+r.Status)
		if anchor.IsZero() {
			out = append(out, "悬挂起点=时间源缺席")
		} else {
			out = append(out, "悬挂起点="+anchor.UTC().Format(time.RFC3339Nano))
		}
	}
	return out
}

// 接线提示（交主 agent / apiserver 归属行，本 agent 不改该文件）：
//  1) internal/apiserver/routes_workflow.go runsPayload：把
//     `timing, reasons := runTimeMetrics(r, now)` 的理由用于 attention 的位置改为
//     先做终态短路——`if metricsinfo.TerminalRunStatus(r.Status) { reasons = nil }`，
//     `runs[].attentionReasons` 与 attention 行同步不受理终态；
//  2) runTimeMetrics 内相位理由循环（第 556 行附近）同样前置
//     `if terminal { break }`，消除「理由存在但不上榜」；
//  3) 批次计数/失败聚合可直接消费 metricsinfo.ProjectBatchAttention 的
//     InFlightCount/ArchivedCount/FailedCount 与 AggregateFailed 选项；
//  4) 终态 run 的 phaseElapsed/totalElapsed 仍由 runTimeMetrics 投影（本投影不碰 timing），
//     满足验收 4「历史耗时不被抹掉」。
