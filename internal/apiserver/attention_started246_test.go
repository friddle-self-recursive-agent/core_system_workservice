// attention_started246_test.go —— issue #246：关注报告 run 证据行的时间源与 runs 读面同源
// （record→history→unknown，标 startedAtSource），零值不渲染 0001-01-01。
package apiserver

import (
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestAttentionRunEvidenceStartedAt246(t *testing.T) {
	at := time.Date(2026, 12, 2, 7, 32, 9, 0, time.UTC)
	hist := workflow.RunRecord{Run: 1107, Workflow: "patrol", StartedAt: time.Time{},
		History: []workflow.HistoryRow{{From: "Idle", To: "Analyzing", On: "advance", At: at.Format(time.RFC3339Nano)}}}
	ev := attentionRunEvidence(hist)
	if got, _ := ev["startedAtSource"].(string); got != "history" {
		t.Fatalf("#246 零 startedAt 应退 history，got=%v", ev)
	}
	if got, _ := ev["at"].(string); got != at.Format(time.RFC3339) {
		t.Fatalf("#246 证据 at 应取 history 退化锚，got=%v", ev)
	}

	unknown := attentionRunEvidence(workflow.RunRecord{Run: 9, Workflow: "patrol"})
	if _, ok := unknown["at"]; ok {
		t.Fatalf("#246 时间源缺席不应投影 at（不渲染 0001-01-01），got=%v", unknown)
	}
	if got, _ := unknown["startedAtSource"].(string); got != "unknown" {
		t.Fatalf("#246 时间源缺席应标 unknown，got=%v", unknown)
	}
}
