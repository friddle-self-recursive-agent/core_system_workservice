package apiserver

import (
	"net/http/httptest"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// TestRunsStorePagedReadFace #182：/v1/workflows/runs?source=store 分页读全量 rt_run_records
// （内存环只留新代的断源课题——持久层读面补本口）；面缺席=503 显式词形；since 游标分页全量。
func TestRunsStorePagedReadFace(t *testing.T) {
	sch := &scheme.Scheme{}
	store, err := runtimestore.Open("memory", "")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	for i := int64(1); i <= 5; i++ {
		if aerr := store.AppendRun(runtimestore.RunRow{
			Run: i, Workflow: "wf", Phase: "Executing", Status: "running",
			StartedAt: "2026-12-01T00:00:00Z", HistoryJSON: "[]",
		}); aerr != nil {
			t.Fatalf("AppendRun: %v", err)
		}
	}
	ts := httptest.NewServer(New(sch, nil, nil, nil, workflow.NewTriggerHub(nil), workflow.NewRunLog(nil), nil, nil, nil,
		WithRunRecordStore(store)))
	defer ts.Close()

	// 分页第一页 limit=3：count=3 且 next 游标=3。
	code, page := get(t, ts, "/v1/workflows/runs?source=store&limit=3")
	if code != 200 {
		t.Fatalf("store 读面应 200，得 %d", code)
	}
	if n, _ := page["count"].(float64); n != 3 {
		t.Fatalf("第一页 count 应 3: %v", page["count"])
	}
	// 2026-12-05 尾窗语义（#313 随行校正断言——原 next==3 期望是升序取头旧词形）：
	// 无 since 首屏=最新窗口（runs 3/4/5），next=页尾游标 5。
	if c, _ := page["next"].(float64); c != 5 {
		t.Fatalf("next 游标应 5（尾窗语义）: %v", page["next"])
	}
	// 第二页 since=3：余 2 条，游标=5（全量可达——494~554 类老 run 不再缺席）。
	code, page2 := get(t, ts, "/v1/workflows/runs?source=store&since=3")
	if code != 200 {
		t.Fatalf("第二页应 200，得 %d", code)
	}
	if n, _ := page2["count"].(float64); n != 2 {
		t.Fatalf("第二页 count 应 2: %v", page2["count"])
	}
	// 非法 limit=显式 400。
	if code, _ := get(t, ts, "/v1/workflows/runs?source=store&limit=0"); code != 400 {
		t.Fatalf("非法 limit 应 400，得 %d", code)
	}
}

// TestDefaultRunsFaceMergesStoreProjection #182 re-fix：默认读面（无 source 参数）必须是
// 持久投影基线 ∪ 内存热数据覆盖——环外 suspended run 全量在列（审批页 run 卡可建），
// 同 run 号内存行优先（推进/回填不落旧值），快照 runs 摘要同一合并源。
func TestDefaultRunsFaceMergesStoreProjection(t *testing.T) {
	sch := &scheme.Scheme{}
	store, err := runtimestore.Open("memory", "")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	for i := int64(1); i <= 5; i++ {
		status, phase, spec := "converged", "Reporting", "{}"
		if i == 3 {
			status, phase, spec = "suspended", "AwaitingApproval", `{"suspendWhy":"approval"}`
		}
		if aerr := store.AppendRun(runtimestore.RunRow{
			Run: i, Workflow: "wf-store", Phase: phase, Status: status,
			StartedAt: "2026-12-01T00:00:00Z", HistoryJSON: "[]", SpecJSON: spec,
		}); aerr != nil {
			t.Fatalf("AppendRun: %v", aerr)
		}
	}
	// 内存环只有 run 1（同号覆盖持久行）——模拟重启后环内热数据。
	runs := workflow.NewRunLog(nil)
	runs.StartRun(workflow.TriggerRecord{Type: "Apply", EventID: "ev-hot", Route: "workflows/wf-hot"},
		workflow.ExecutorBinding{Target: "root-agent"})

	ts := httptest.NewServer(New(sch, nil, nil, nil, workflow.NewTriggerHub(nil), runs, nil, nil, nil,
		WithRunRecordStore(store)))
	defer ts.Close()

	code, page := get(t, ts, "/v1/workflows/runs")
	if code != 200 {
		t.Fatalf("默认读面应 200，得 %d: %v", code, page)
	}
	if n, _ := page["count"].(float64); n != 5 {
		t.Fatalf("默认读面应合并为 5 行（环外持久 run 全量），得 %v", page["count"])
	}
	byRun := map[float64]map[string]any{}
	for _, raw := range page["runs"].([]any) {
		row := raw.(map[string]any)
		byRun[row["run"].(float64)] = row
	}
	if got := byRun[1]["workflow"]; got != "wf-hot" {
		t.Fatalf("同 run 号内存热数据应覆盖持久行，run1 workflow=%v", got)
	}
	if byRun[3] == nil {
		t.Fatalf("环外 suspended run 3 应全量在列: %v", byRun)
	}
	if got := byRun[3]["status"]; got != "suspended" {
		t.Fatalf("run3 status 应 suspended: %v", got)
	}
	if got := byRun[3]["suspendWhy"]; got != "approval" {
		t.Fatalf("run3 suspendWhy 应从持久侧车恢复: %v", got)
	}

	// 快照 runs 摘要同一合并源：挂起 run 全量并入 recent（审批卡数据源）。
	code, snap := get(t, ts, "/v1/snapshot")
	if code != 200 {
		t.Fatalf("snapshot 应 200，得 %d", code)
	}
	summary := snap["runs"].(map[string]any)
	if n, _ := summary["count"].(float64); n != 5 {
		t.Fatalf("snapshot runs.count 应为合并后 5，得 %v", summary["count"])
	}
	found := false
	for _, raw := range summary["recent"].([]any) {
		if raw.(map[string]any)["run"].(float64) == 3 {
			found = true
		}
	}
	if !found {
		t.Fatalf("snapshot recent 应含环外 suspended run 3: %v", summary["recent"])
	}
}
