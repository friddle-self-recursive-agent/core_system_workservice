// routes_workflow_time_test.go —— issue #31 runs 时间轴投影验收：
// startedAt/history 时间戳聚合 lastTransitionAt/totalElapsed/phaseElapsed/suspendedFor，
// 超阈值 run 自动进关注报告。时间源缺席=诚实空词形（不伪造耗时）。
package apiserver

import (
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestRunTimeMetricsTerminal(t *testing.T) {
	base := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	r := workflow.RunRecord{
		Run: 1, Status: workflow.RunConverged, Phase: "Reporting",
		StartedAt: base.Add(-10 * time.Minute),
		History: []workflow.HistoryRow{
			{From: "Analyzing", To: "Executing", At: base.Add(-7 * time.Minute).Format(time.RFC3339Nano)},
			{From: "Executing", To: "Reporting", At: base.Add(-3 * time.Minute).Format(time.RFC3339Nano)},
			{From: "Reporting", To: "Reporting", On: "converged", At: base.Add(-1 * time.Minute).Format(time.RFC3339Nano)},
		},
	}
	got, reasons := runTimeMetrics(r, base)
	if got["lastTransitionAt"] != base.Add(-1*time.Minute).Format(time.RFC3339Nano) {
		t.Errorf("lastTransitionAt 应=末次迁移时刻: %v", got["lastTransitionAt"])
	}
	if got["totalElapsed"] != "9m0s" {
		t.Errorf("totalElapsed 应=9m0s（终态截止末次迁移）: %v", got["totalElapsed"])
	}
	phases := got["phaseElapsed"].([]map[string]any)
	if len(phases) != 3 {
		t.Fatalf("phaseElapsed 应=3 段: %v", phases)
	}
	want := []struct{ phase, elapsed string }{
		{"Analyzing", "3m0s"}, {"Executing", "4m0s"}, {"Reporting", "2m0s"},
	}
	for i, w := range want {
		if phases[i]["phase"] != w.phase || phases[i]["elapsed"] != w.elapsed {
			t.Errorf("phaseElapsed[%d] 应=%s/%s，得 %v", i, w.phase, w.elapsed, phases[i])
		}
	}
	if reasons != nil {
		t.Errorf("未超阈值不应上榜: %v", reasons)
	}
	if _, ok := got["suspendedFor"]; ok {
		t.Errorf("非挂起 run 不应投影 suspendedFor")
	}
}

func TestRunTimeMetricsSuspendedOverThreshold(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	r := workflow.RunRecord{
		Run: 2, Status: workflow.RunSuspended, Phase: "AwaitingApproval",
		StartedAt: now.Add(-40 * time.Minute),
		History: []workflow.HistoryRow{
			{From: "AwaitingApproval", To: "AwaitingApproval", On: "ApprovalNeeded", At: now.Add(-35 * time.Minute).Format(time.RFC3339Nano)},
		},
	}
	got, reasons := runTimeMetrics(r, now)
	if got["suspendedFor"] != "35m0s" {
		t.Errorf("suspendedFor 应=35m0s: %v", got["suspendedFor"])
	}
	if got["totalElapsed"] != "40m0s" {
		t.Errorf("totalElapsed 应=40m0s（在途截止查询时刻）: %v", got["totalElapsed"])
	}
	if len(reasons) == 0 {
		t.Fatal("悬挂>30min / 单相位>15min 应上榜")
	}
	joined := strings.Join(reasons, " ")
	if !strings.Contains(joined, "悬挂") || !strings.Contains(joined, "相位") {
		t.Errorf("关注理由应含悬挂+相位两类: %v", reasons)
	}
}

func TestRunTimeMetricsAbsentSource(t *testing.T) {
	now := time.Now().UTC()
	got, reasons := runTimeMetrics(workflow.RunRecord{Run: 3, Status: workflow.RunTriggered}, now)
	if got["lastTransitionAt"] != nil || got["totalElapsed"] != nil {
		t.Errorf("时间源缺席应=null 不编造: %v", got)
	}
	if phases := got["phaseElapsed"].([]map[string]any); len(phases) != 0 {
		t.Errorf("零轨迹 phaseElapsed 应为空数组: %v", phases)
	}
	if reasons != nil {
		t.Errorf("零轨迹不应上榜: %v", reasons)
	}
}

func TestRunsPayloadAttentionAggregation(t *testing.T) {
	now := time.Now().UTC()
	st := workflow.RunState{
		Runs: []workflow.RunRecord{
			{
				Run: 9, Workflow: "dev-delivery", Status: workflow.RunSuspended, Phase: "AwaitingApproval",
				StartedAt: now.Add(-40 * time.Minute),
				History: []workflow.HistoryRow{
					{From: "AwaitingApproval", To: "AwaitingApproval", On: "ApprovalNeeded", At: now.Add(-35 * time.Minute).Format(time.RFC3339Nano)},
				},
			},
		},
	}
	payload := runsPayload(st)
	att := payload["attention"].([]map[string]any)
	if len(att) != 1 || att[0]["run"] != int64(9) {
		t.Fatalf("超阈值 run 应进关注报告: %v", att)
	}
	run := payload["runs"].([]map[string]any)[0]
	if _, ok := run["attentionReasons"]; !ok {
		t.Errorf("run 应随行 attentionReasons: %v", run)
	}
	for _, key := range []string{"lastTransitionAt", "totalElapsed", "phaseElapsed"} {
		if _, ok := run[key]; !ok {
			t.Errorf("run 缺时间轴载荷键 %s: %v", key, run)
		}
	}
}
