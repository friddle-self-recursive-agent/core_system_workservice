// w6att_attention_test.go —— issue #92 关注报告终态噪声治理单测：
// 终态零 attention（failed/converged/canceled/cancelled/done/ok/success）/
// suspended 超阈值恰好 1 条关注项且理由带 status+证据/undere-threshold 不上榜/
// failed 批次聚合不逐条/在途相位停留仍保留/时间源缺席不伪造/载荷键兼容。
package metricsinfo

import (
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// w6attBase 固定观测点（避免墙钟抖动导致阈值判定不稳定）。
var w6attBase = time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)

// w6attRun 构造一条带 1h AwaitingApproval 历史 dwell 的 run（终态时旧实现必产
// 「相位 AwaitingApproval 停留 1h0m0s」噪声理由）。
func w6attRun(run int64, status, phase string) workflow.RunRecord {
	return workflow.RunRecord{
		Run: run, Workflow: "dev-delivery", Status: status, Phase: phase,
		StartedAt: w6attBase.Add(-2 * time.Hour),
		History: []workflow.HistoryRow{
			{From: "AwaitingApproval", To: phase, On: "terminal", At: w6attBase.Add(-time.Hour).Format(time.RFC3339Nano)},
		},
	}
}

// TestW6AttTerminalRunsZeroAttention 终态 run 零 attention：六类终态词形全部短路，
// 既不留理由也不进关注项；批次计数仍如实记归档/失败数（便于区分计数）。
func TestW6AttTerminalRunsZeroAttention(t *testing.T) {
	for _, status := range []string{
		workflow.RunFailed, workflow.RunConverged, "canceled", "cancelled", "done", "ok", "success",
	} {
		t.Run(status, func(t *testing.T) {
			r := w6attRun(9, status, "Failed")
			if !TerminalRunStatus(status) {
				t.Fatalf("终态词形 %q 应识别为终态", status)
			}
			if got := RunAttentionReasons(r, w6attBase); got != nil {
				t.Fatalf("终态 run 不应产 attention 理由: %v", got)
			}
			if got := ProjectRunAttention(r, w6attBase); got != nil {
				t.Fatalf("终态 run 不应产关注项: %+v", got)
			}
			rep := ProjectBatchAttention([]workflow.RunRecord{r}, w6attBase, AttentionOptions{})
			if len(rep.Items) != 0 || rep.InFlightCount != 0 || rep.ArchivedCount != 1 {
				t.Fatalf("终态 run 应零 attention + 归档 1: %+v", rep)
			}
			if status == workflow.RunFailed && rep.FailedCount != 1 {
				t.Fatalf("failed 应计入 FailedCount: %+v", rep)
			}
		})
	}
}

// TestW6AttSuspendedOverThresholdOneItem 真挂死（suspended 超 30min）恰好 1 条
// 关注项；理由随行真实 status 与证据（悬挂起点时间戳），不是「相位停留」空话。
func TestW6AttSuspendedOverThresholdOneItem(t *testing.T) {
	since := w6attBase.Add(-9*time.Hour - 30*time.Minute)
	hung := workflow.RunRecord{
		Run: 252, Workflow: "core-workflow", Status: workflow.RunSuspended, Phase: "Planning",
		StartedAt: w6attBase.Add(-10 * time.Hour),
		History: []workflow.HistoryRow{
			{From: "Analyzing", To: "Planning", On: "advance", At: since.Format(time.RFC3339Nano)},
		},
	}
	rep := ProjectBatchAttention([]workflow.RunRecord{hung}, w6attBase, AttentionOptions{})
	if len(rep.Items) != 1 || rep.InFlightCount != 1 || rep.ArchivedCount != 0 {
		t.Fatalf("悬挂 run 应恰好 1 条在途关注项: %+v", rep)
	}
	item := rep.Items[0]
	if item.Run != 252 || item.Status != workflow.RunSuspended {
		t.Fatalf("关注项应带真实 run/status: %+v", item)
	}
	joined := strings.Join(item.Reasons, " ")
	if !strings.Contains(joined, "悬挂") || !strings.Contains(joined, "9h30m0s") ||
		!strings.Contains(joined, "status=suspended") {
		t.Fatalf("悬挂理由应含时长/status/证据: %v", item.Reasons)
	}
	if !strings.Contains(joined, since.Format(time.RFC3339Nano)) {
		t.Fatalf("理由应带悬挂起点证据: %v", item.Reasons)
	}
	if len(item.Evidence) == 0 {
		t.Fatal("关注项应带证据行")
	}
	payload := item.Payload()
	for _, key := range []string{"run", "workflow", "status", "reasons", "evidence"} {
		if _, ok := payload[key]; !ok {
			t.Fatalf("关注载荷缺键 %s: %v", key, payload)
		}
	}

	// 未超阈值（悬挂 5min）不产关注——阈值没有被一刀切放宽。
	recent := workflow.RunRecord{
		Run: 253, Status: workflow.RunSuspended, Phase: "Executing",
		StartedAt: w6attBase.Add(-10 * time.Minute),
		History: []workflow.HistoryRow{
			{From: "Planning", To: "Executing", On: "advance", At: w6attBase.Add(-5 * time.Minute).Format(time.RFC3339Nano)},
		},
	}
	if got := ProjectBatchAttention([]workflow.RunRecord{recent}, w6attBase, AttentionOptions{}); len(got.Items) != 0 {
		t.Fatalf("未超阈值不应上榜: %+v", got.Items)
	}
}

// TestW6AttFailedAggregateNotPerRun failed 批次聚合不逐条：3 条 failed + 1 条
// converged 全归档；AggregateFailed=true 只多 1 条「本批失败 3」摘要，不出现
// 3 条带 run 序号的噪声。
func TestW6AttFailedAggregateNotPerRun(t *testing.T) {
	runs := []workflow.RunRecord{
		w6attRun(9, workflow.RunFailed, "Failed"),
		w6attRun(10, workflow.RunFailed, "Failed"),
		w6attRun(117, workflow.RunFailed, "Failed"),
		w6attRun(21, workflow.RunConverged, "Reporting"),
		{
			Run: 252, Status: workflow.RunSuspended, Phase: "Planning",
			StartedAt: w6attBase.Add(-10 * time.Hour),
			History: []workflow.HistoryRow{
				{From: "Analyzing", To: "Planning", On: "advance", At: w6attBase.Add(-9 * time.Hour).Format(time.RFC3339Nano)},
			},
		},
	}
	plain := ProjectBatchAttention(runs, w6attBase, AttentionOptions{})
	if len(plain.Items) != 1 || plain.Items[0].Run != 252 {
		t.Fatalf("默认选项只应留真挂死 1 条: %+v", plain.Items)
	}
	if plain.ArchivedCount != 4 || plain.FailedCount != 3 || plain.InFlightCount != 1 {
		t.Fatalf("区分计数应=在途 1/归档 4/失败 3: %+v", plain)
	}

	agg := ProjectBatchAttention(runs, w6attBase, AttentionOptions{AggregateFailed: true})
	if len(agg.Items) != 2 {
		t.Fatalf("失败聚合后应=真挂死 1 + 摘要 1: %+v", agg.Items)
	}
	var summary *RunAttention
	for i := range agg.Items {
		it := &agg.Items[i]
		if strings.Contains(strings.Join(it.Reasons, " "), "本批失败") {
			summary = it
		}
		for _, noisyRun := range []int64{9, 10, 117, 21} {
			if it.Run == noisyRun {
				t.Fatalf("终态 run %d 不应逐条进 attention: %+v", noisyRun, it)
			}
		}
	}
	if summary == nil {
		t.Fatal("缺失败聚合摘要")
	}
	if !strings.Contains(strings.Join(summary.Reasons, " "), "本批失败 3") {
		t.Fatalf("摘要应写明失败数: %v", summary.Reasons)
	}
	if summary.Status != workflow.RunFailed {
		t.Fatalf("摘要应标真实终态 status=failed: %+v", summary)
	}
}

// TestW6AttInFlightPhaseDwellStillReported 终态过滤不是一刀切：在途 run 单相位
// 超 15min 仍照常上榜（既有 #31 行为面不回退）。
func TestW6AttInFlightPhaseDwellStillReported(t *testing.T) {
	r := workflow.RunRecord{
		Run: 300, Status: workflow.RunTriggered, Phase: "Executing",
		StartedAt: w6attBase.Add(-20 * time.Minute),
	}
	rep := ProjectBatchAttention([]workflow.RunRecord{r}, w6attBase, AttentionOptions{})
	if len(rep.Items) != 1 {
		t.Fatalf("在途相位超阈值应上榜: %+v", rep.Items)
	}
	joined := strings.Join(rep.Items[0].Reasons, " ")
	if !strings.Contains(joined, "相位 Executing") || !strings.Contains(joined, "status=triggered") {
		t.Fatalf("在途理由应含相位/status: %v", rep.Items[0].Reasons)
	}
}

// TestW6AttAbsentTimingSources 时间源缺席诚实空词形（无 panic、无伪耗时、无理由）。
func TestW6AttAbsentTimingSources(t *testing.T) {
	for _, status := range []string{workflow.RunTriggered, workflow.RunSuspended} {
		r := workflow.RunRecord{Run: 1, Status: status, History: []workflow.HistoryRow{
			{From: "X", To: "Y", At: "not-a-timestamp"}, // 坏时间戳不冒充迁移点
		}}
		if got := RunAttentionReasons(r, w6attBase); got != nil {
			t.Fatalf("时间源缺席不应产理由 (%s): %v", status, got)
		}
		if got := ProjectRunAttention(r, w6attBase); got != nil {
			t.Fatalf("时间源缺席不应产关注项 (%s): %+v", status, got)
		}
	}
}

// TestW6AttSuspendedNoStartedAtFallback246 挂死判定换锚（#246）：history 无有效 at 时，
// 即便 StartedAt 很旧也不能拿它当「悬挂多久」的锚——那正是 timer run 天文数字的来源；
// 时间源缺席=诚实空（无理由），不用 startedAt 冒充。
func TestW6AttSuspendedNoStartedAtFallback246(t *testing.T) {
	r := workflow.RunRecord{
		Run: 1107, Workflow: "patrol", Status: workflow.RunSuspended, Phase: "Analyzing",
		StartedAt: w6attBase.Add(-48 * time.Hour),
		History:   []workflow.HistoryRow{{From: "Idle", To: "Analyzing", On: "advance"}},
	}
	for _, reason := range RunAttentionReasons(r, w6attBase) {
		if strings.Contains(reason, "悬挂") {
			t.Fatalf("#246 history 无有效 at 时不应以 startedAt 冒充挂死锚，got=%v", reason)
		}
	}

	// 有进入挂起态的 history 时刻：挂死锚取该时刻（9h30m），而非 48h 前的 startedAt。
	since := w6attBase.Add(-9*time.Hour - 30*time.Minute)
	r.History = []workflow.HistoryRow{{From: "Executing", To: "Analyzing", On: "advance", At: since.Format(time.RFC3339Nano)}}
	got := RunAttentionReasons(r, w6attBase)
	joined := strings.Join(got, " ")
	if !strings.Contains(joined, "9h30m0s") || strings.Contains(joined, "48h0m0s") {
		t.Fatalf("#246 挂死锚应取 lastSuspendedAt（9h30m）而非 startedAt，got=%v", got)
	}
}

// TestW6AttEvidenceNoZeroStartedAt246 证据行不把零值 startedAt 渲染成 0001-01-01：
// 零值按 history 最早有效轨迹退化，并标时间源。
func TestW6AttEvidenceNoZeroStartedAt246(t *testing.T) {
	at := w6attBase.Add(-2 * time.Hour)
	r := workflow.RunRecord{
		Run: 1, Status: workflow.RunTriggered, Phase: "Executing",
		History: []workflow.HistoryRow{{From: "Idle", To: "Executing", On: "advance", At: at.Format(time.RFC3339Nano)}},
	}
	ev := strings.Join(attentionEvidence(r, w6attBase), " ")
	if strings.Contains(ev, "0001-01-01") {
		t.Fatalf("#246 证据行不得渲染零值 startedAt: %v", ev)
	}
	if !strings.Contains(ev, at.Format(time.RFC3339Nano)) {
		t.Fatalf("#246 证据行应带 history 退化锚: %v", ev)
	}
}
