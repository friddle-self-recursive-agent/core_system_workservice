package apiserver

import (
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// TestRunsPayloadFailureReason #151：failed run 投影带失败原因展示形态
// （inner-timeout 轨迹行合成人话 + 边词），非失败 run 零键。
func TestRunsPayloadFailureReason(t *testing.T) {
	at := time.Now().UTC().Format(time.RFC3339Nano)
	st := workflow.RunState{Runs: []workflow.RunRecord{{
		Run: 438, Workflow: "wf", Phase: "Analyzing", Status: workflow.RunFailed,
		StartedAt: time.Now().UTC(),
		History: []workflow.HistoryRow{
			{From: "Analyzing", To: "Analyzing", On: workflow.EdgeInnerSpawn, At: at},
			{From: "Analyzing", To: "Analyzing", On: workflow.EdgeInnerRetry, At: at, Note: "inner 无回执——指数退避后自动重派一次（缺口可见）"},
			{From: "Analyzing", To: "Analyzing", On: workflow.EdgeInnerTimeout, At: at, Note: "inner 执行挂起超限（LLM 调用无回执——重派后仍无回执，失败终态，缺口可见）",
				Evidence: `{"connector":"connectops-gh","op":"workflow-dispatch","params":{"workflow":"build-image.yml"}}`},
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
	// #244 失败证据随行（页面可展开核对派发参数/错误），并进入 history 行投影。
	if ev, _ := failed["failureEvidence"].(string); !strings.Contains(ev, `"op":"workflow-dispatch"`) || !strings.Contains(ev, "build-image.yml") {
		t.Fatalf("#244 failed run 应带 failureEvidence: %v", failed["failureEvidence"])
	}
	if ph, _ := failed["failurePhase"].(string); ph != "Analyzing" {
		t.Fatalf("#244 failurePhase 应=失败行 to: %v", failed["failurePhase"])
	}
	hist := failed["history"].([]map[string]any)
	if len(hist) == 0 || hist[len(hist)-1]["evidence"] == nil {
		t.Fatalf("#244 history 行应投影 evidence: %v", hist)
	}
	if _, ok := items[1]["failureReason"]; ok {
		t.Fatal("#151 非 failed run 不应投影 failureReason 键")
	}
}

// TestRunsStorePayloadFailureEvidence #244：持久分页历史行同样投影失败证据（不只内存环面）。
func TestRunsStorePayloadFailureEvidence(t *testing.T) {
	at := time.Now().UTC().Format(time.RFC3339Nano)
	hist := `[{"from":"Publishing","to":"Publishing","on":"connectops-timeout","at":"` + at + `","note":"connectops 挂起重试后仍无回执","evidence":"{\"connector\":\"connectops-gh\",\"op\":\"workflow-dispatch\"}"}]`
	out := runsStorePayload([]runtimestore.RunRow{{
		Run: 1089, Workflow: "gh-issue-trigger", Phase: "Publishing", Status: workflow.RunFailed,
		HistoryJSON: hist,
	}})
	items := out["runs"].([]map[string]any)
	item := items[0]
	if ev, _ := item["failureEvidence"].(string); !strings.Contains(ev, "workflow-dispatch") {
		t.Fatalf("#244 持久分页应投影 failureEvidence: %v", item)
	}
	if on, _ := item["failureEdge"].(string); on != workflow.EdgeOpsTimeout {
		t.Fatalf("#244 持久分页 failureEdge 应=connectops-timeout: %v", item["failureEdge"])
	}
}

func TestRecoveredRunKeepsHistoryOnly(t *testing.T) {
	r := workflow.RunRecord{Status: workflow.RunConverged, Phase: "Reporting", History: []workflow.HistoryRow{
		{From: "Executing", To: "Executing", On: "agentcli-error", Note: "会话失败"},
		{From: "Executing", To: "Executing", On: "agentcli-resume"},
		{From: "Executing", To: "Reporting", On: "advance"},
	}}
	if _, ok := failureRowOf(r); ok || len(r.History) != 3 {
		t.Fatal("stale failure after recovery")
	}
	r.Status = workflow.RunFailed
	if _, ok := failureRowOf(r); !ok {
		t.Fatal("lost failure evidence")
	}
}
