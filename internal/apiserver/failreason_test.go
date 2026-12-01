package apiserver

import (
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// TestRunsPayloadFailureReason #151：failed run 投影带失败原因上屏词形
//（inner-timeout 轨迹行合成人话 + 边词），非失败 run 零键不冒充。
func TestRunsPayloadFailureReason(t *testing.T) {
	at := time.Now().UTC().Format(time.RFC3339Nano)
	st := workflow.RunState{Runs: []workflow.RunRecord{{
		Run: 438, Workflow: "wf", Phase: "Analyzing", Status: workflow.RunFailed,
		StartedAt: time.Now().UTC(),
		History: []workflow.HistoryRow{
			{From: "Analyzing", To: "Analyzing", On: workflow.EdgeInnerSpawn, At: at},
			{From: "Analyzing", To: "Analyzing", On: workflow.EdgeInnerRetry, At: at, Note: "inner 无回执——指数退避后自动重派一次（缺口可见）"},
			{From: "Analyzing", To: "Analyzing", On: workflow.EdgeInnerTimeout, At: at, Note: "inner 执行挂起超限（LLM 调用无回执——重派后仍无回执，失败终态，缺口可见）"},
		},
	}, {
		Run: 439, Workflow: "wf", Phase: "Executing", Status: workflow.RunRunning,
		StartedAt: time.Now().UTC(),
	}}}
	out := runsPayload(st)
	items := out["runs"].([]map[string]any)
	failed := items[0]
	if r, _ := failed["failureReason"].(string); !strings.Contains(r, "超限") {
		t.Fatalf("#151 failed run 应带 failureReason 人话: %v", failed["failureReason"])
	}
	if on, _ := failed["failureEdge"].(string); on != workflow.EdgeInnerTimeout {
		t.Fatalf("#151 failureEdge 应=inner-timeout: %v", failed["failureEdge"])
	}
	if _, ok := items[1]["failureReason"]; ok {
		t.Fatal("#151 非 failed run 不应投影 failureReason 键")
	}
}
