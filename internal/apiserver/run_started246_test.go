// run_started246_test.go —— issue #246：TimerTick run startedAt 零值的读面退化口径
// （startedAtSource/hungMinutes）在内存面与持久分页面同词形。
package apiserver

import (
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// TestRunsPayloadStartedAtFallback246 零 startedAt 依次按 history→trigger→unknown 退化，
// 不投影 0001-01-01；挂起 run 同时给出 lastSuspendedAt/hungMinutes（>20min 判 hung）。
func TestRunsPayloadStartedAtFallback246(t *testing.T) {
	now := time.Now().UTC()
	histAt := now.Add(-25 * time.Minute)
	triggerAt := now.Add(-40 * time.Minute)
	st := workflow.RunState{Runs: []workflow.RunRecord{
		{
			Run: 1107, Workflow: "gh-issue-trigger", Type: "TimerTick", Status: workflow.RunSuspended,
			Phase: "Analyzing", TriggerSeq: 7,
			History: []workflow.HistoryRow{
				{From: "Idle", To: "Analyzing", On: workflow.EdgeAdvance}, // 首条无 at
				{From: "Analyzing", To: "Analyzing", On: workflow.EdgeInnerSpawn,
					At: histAt.Format(time.RFC3339Nano)},
			},
		},
		{
			Run: 1108, Workflow: "gh-issue-trigger", Type: "TimerTick", Status: workflow.RunRunning,
			TriggerSeq: 8, // 无 startedAt/无 history → trigger 兜底
		},
		{
			Run: 1109, Workflow: "gh-issue-trigger", Status: workflow.RunRunning, TriggerSeq: 9, // 全缺
		},
	}}
	out := runsPayloadWith(st, func(seq int64) (time.Time, bool) {
		if seq == 8 {
			return triggerAt, true
		}
		return time.Time{}, false
	})
	items := out["runs"].([]map[string]any)

	r1107 := items[0]
	if src, _ := r1107["startedAtSource"].(string); src != "history" {
		t.Fatalf("#246 零 startedAt 应退 history，got=%v", r1107["startedAtSource"])
	}
	if got, _ := r1107["startedAt"].(string); got != histAt.Format(time.RFC3339Nano) {
		t.Fatalf("#246 startedAt 应=最早有效 history，got=%v", r1107["startedAt"])
	}
	if got, _ := r1107["lastSuspendedAt"].(string); got != histAt.Format(time.RFC3339Nano) {
		t.Fatalf("#246 lastSuspendedAt 应=挂起轨迹末条，got=%v", r1107["lastSuspendedAt"])
	}
	mins, ok := r1107["hungMinutes"].(float64)
	if !ok || mins < 24.5 || mins > 25.5 {
		t.Fatalf("#246 hungMinutes 应≈25，got=%v", r1107["hungMinutes"])
	}
	if hung, _ := r1107["hung"].(bool); !hung {
		t.Fatalf("#246 >20min 应判 hung: %v", r1107)
	}

	r1108 := items[1]
	if src, _ := r1108["startedAtSource"].(string); src != "trigger" {
		t.Fatalf("#246 无 history 应退 trigger，got=%v", r1108["startedAtSource"])
	}
	if got, _ := r1108["startedAt"].(string); got != triggerAt.Format(time.RFC3339Nano) {
		t.Fatalf("#246 trigger 兜底时刻不符，got=%v", r1108["startedAt"])
	}

	r1109 := items[2]
	if src, _ := r1109["startedAtSource"].(string); src != "unknown" {
		t.Fatalf("#246 无时间源应 unknown，got=%v", r1109["startedAtSource"])
	}
	if r1109["startedAt"] != nil {
		t.Fatalf("#246 unknown 不应投影 0001-01-01，got=%v", r1109["startedAt"])
	}
	if _, ok := r1109["hungMinutes"]; ok {
		t.Fatalf("#246 非挂起 run 不应投影 hungMinutes: %v", r1109)
	}
}

// TestRunsStorePayloadStartedAtFallback246 持久分页（auto-audit 的 source=store 查询面）
// 同样给出来源/挂起字段，旧零值行不再返回 0001-01-01。
func TestRunsStorePayloadStartedAtFallback246(t *testing.T) {
	now := time.Now().UTC()
	histAt := now.Add(-30 * time.Minute)
	hist := `[{"from":"Analyzing","to":"Analyzing","on":"inner-spawn","at":"` +
		histAt.Format(time.RFC3339Nano) + `"}]`
	out := runsStorePayloadWith([]runtimestore.RunRow{{
		Run: 1107, Workflow: "gh-issue-trigger", Type: "TimerTick",
		Phase: "Analyzing", Status: workflow.RunSuspended, TriggerSeq: 7,
		StartedAt: "0001-01-01T00:00:00Z", HistoryJSON: hist,
	}}, nil)
	item := out["runs"].([]map[string]any)[0]
	if src, _ := item["startedAtSource"].(string); src != "history" {
		t.Fatalf("#246 持久面零 startedAt 应退 history，got=%v", item["startedAtSource"])
	}
	if got, _ := item["startedAt"].(string); got != histAt.Format(time.RFC3339Nano) {
		t.Fatalf("#246 持久面 startedAt 应=history 时刻，got=%v", item["startedAt"])
	}
	if got, _ := item["lastSuspendedAt"].(string); got != histAt.Format(time.RFC3339Nano) {
		t.Fatalf("#246 持久面应带 lastSuspendedAt，got=%v", item["lastSuspendedAt"])
	}
	if mins, ok := item["hungMinutes"].(float64); !ok || mins < 29.5 || mins > 30.5 {
		t.Fatalf("#246 持久面 hungMinutes 应≈30，got=%v", item["hungMinutes"])
	}
}

// TestRunsPayloadStartedAtRecord246 正常落值 run 仍标 record（既有行为面零翻转）。
func TestRunsPayloadStartedAtRecord246(t *testing.T) {
	at := time.Now().UTC().Add(-5 * time.Minute)
	out := runsPayload(workflow.RunState{Runs: []workflow.RunRecord{{
		Run: 1, Status: workflow.RunRunning, StartedAt: at,
	}}})
	item := out["runs"].([]map[string]any)[0]
	if src, _ := item["startedAtSource"].(string); src != "record" {
		t.Fatalf("#246 落值 run 应 source=record，got=%v", item["startedAtSource"])
	}
}

// TestRunsPayloadHungWithoutHistory246 挂起 run 的 history 无有效 at 时 hungMinutes/
// suspendedFor 均缺席，不得用 startedAt 冒充挂死锚（旧 timer run 的 startedAt 可能
// 为零值或远早于挂起，正是 #246 天文数字的来源）。
func TestRunsPayloadHungWithoutHistory246(t *testing.T) {
	now := time.Now().UTC()
	out := runsPayload(workflow.RunState{Runs: []workflow.RunRecord{{
		Run: 1110, Status: workflow.RunSuspended, Phase: "Executing",
		StartedAt: now.Add(-2 * time.Hour),
		History:   []workflow.HistoryRow{{From: "Idle", To: "Executing", On: workflow.EdgeAdvance}},
	}}})
	item := out["runs"].([]map[string]any)[0]
	if _, ok := item["hungMinutes"]; ok {
		t.Fatalf("#246 history 无有效 at 不应投影 hungMinutes: %v", item)
	}
	if _, ok := item["suspendedFor"]; ok {
		t.Fatalf("#246 history 无有效 at 不应投影 suspendedFor（不以 startedAt 冒充）: %v", item)
	}
}
