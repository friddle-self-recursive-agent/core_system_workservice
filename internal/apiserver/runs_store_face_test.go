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
	if c, _ := page["next"].(float64); c != 3 {
		t.Fatalf("next 游标应 3: %v", page["next"])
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
