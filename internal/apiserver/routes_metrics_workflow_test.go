// routes_metrics_workflow_test.go —— issue #354 读面验收：
// `GET /v1/metrics/workflows?wf=&from=&to=` per-workflow 日曲线 + P50/P95 + 缺参 400 + 诚实空态。
package apiserver

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type metricsRunFace struct{ st workflow.RunState }

func (f metricsRunFace) State() workflow.RunState { return f.st }

func Test354MetricsWorkflowsAggregateAndDayCurve(t *testing.T) {
	base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	mk := func(n int64, tokens int64, at time.Time) workflow.RunRecord {
		return workflow.RunRecord{
			Run: n, Workflow: "gh-issue-trigger", Status: workflow.RunConverged, StartedAt: at,
			LLMSnapshots: []workflow.LLMSnapshot{{
				Node: "judge", Op: "judge", Model: "m",
				Usage: &workflow.LLMUsage{PromptTokens: tokens, CompletionTokens: 10, TotalTokens: tokens + 10, Source: "openai-usage"},
				ContextSize: &workflow.ContextSize{TotalBytes: 1000, EstTokens: 500},
				Relevance:   &workflow.Relevance{Injected: 2, Low: 1, Mean: 50, Buckets: map[string]int{"20-39": 1, "60-79": 1}},
			}},
			History: []workflow.HistoryRow{{From: "Idle", To: "Reporting", On: "advance", At: at.Add(time.Minute).Format(time.RFC3339Nano)}},
		}
	}
	st := workflow.RunState{Runs: []workflow.RunRecord{
		mk(1, 100, base), mk(2, 200, base), mk(3, 300, base.AddDate(0, 0, 1)),
		mk(4, 40, base.AddDate(0, 0, 2)), // 窗口外（to=12-09）
	}}
	srv := httptest.NewServer(New(&scheme.Scheme{}, nil, nil, nil, nil, metricsRunFace{st}, nil, nil, nil))
	defer srv.Close()

	resp, err := srv.Client().Get(srv.URL + "/v1/metrics/workflows?wf=gh-issue-trigger&from=2026-12-08&to=2026-12-09")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	var body struct {
		Workflows []workflowMetricsRow `json:"workflows"`
		Scanned   int                  `json:"scanned"`
		Total     int                  `json:"total"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Total != 1 || body.Scanned != 3 {
		t.Fatalf("窗口过滤失配: total=%d scanned=%d", body.Total, body.Scanned)
	}
	row := body.Workflows[0]
	if row.Runs != 3 || row.TotalTokens != 630 || row.PromptTokens != 600 || row.CompletionTokens != 30 {
		t.Fatalf("聚合失配: %+v", row)
	}
	if row.P50Tokens != 210 || row.P95Tokens != 310 {
		t.Fatalf("P50/P95 失配: %+v", row)
	}
	if len(row.Days) != 2 || row.Days[0].Day != "2026-12-08" || row.Days[1].Runs != 1 {
		t.Fatalf("日曲线失配: %+v", row.Days)
	}
	if row.LowShare != 0.5 || row.ReuseRate != 0 {
		t.Fatalf("相关性聚合失配: %+v", row)
	}
}

func Test354MetricsWorkflowsBadDateAndEmpty(t *testing.T) {
	srv := httptest.NewServer(New(&scheme.Scheme{}, nil, nil, nil, nil, metricsRunFace{}, nil, nil, nil))
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL + "/v1/metrics/workflows?from=not-a-date")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("坏日期应 400，得 %d", resp.StatusCode)
	}
	resp2, err := srv.Client().Get(srv.URL + "/v1/metrics/workflows")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(resp2.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["total"] != float64(0) {
		t.Fatalf("空投影 total 应为 0，得 %v", body["total"])
	}
}
