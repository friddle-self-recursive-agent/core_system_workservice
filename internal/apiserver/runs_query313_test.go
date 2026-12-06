// runs_query313_test.go —— #313 workflow 详情页加载性能回归锚：
//   - store 下推查询 ListRunsQuery：workflow 维过滤 + 瘦投影（SQLite/Memory 双实现同语义）；
//   - /v1/workflows/runs?source=store&workflow=&limit=：服务端过滤 + 默认瘦投影词形
//     （history/llmSnapshots/rawSessions 等重载荷不在列表——详情按需走单 run trace 面）；
//   - before=N 反向真分页：降序页 + hasMore/next（「加载更早」不再 since 盲翻）。
package apiserver

import (
	"net/http/httptest"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func seed313Store(t *testing.T) *runtimestore.MemoryStore {
	t.Helper()
	store, err := runtimestore.Open("memory", "")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	heavy := `{"llmSnapshots":"` + `[{\"prompt\":\"` + bigPad(1024) + `\"}]` + `","rawSessions":"[{\"sessionId\":\"s1\"}]"}`
	for i := int64(1); i <= 6; i++ {
		wf := "daily-page-audit"
		if i%2 == 0 {
			wf = "other-wf"
		}
		if err := store.AppendRun(runtimestore.RunRow{
			Run: i * 10, Workflow: wf, Phase: "Executing", Status: "converged",
			StartedAt: "2026-12-01T00:00:00Z", HistoryJSON: "[]", SpecJSON: heavy,
		}); err != nil {
			t.Fatalf("AppendRun: %v", err)
		}
	}
	return store.(*runtimestore.MemoryStore)
}

func bigPad(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'x'
	}
	return string(b)
}

func Test313StoreListRunsQueryFilterSlim(t *testing.T) {
	store := seed313Store(t)
	// workflow 维下推：只回该 workflow 的行（升序、Cursor 随行）。
	rows, err := store.ListRunsQuery(runtimestore.RunQuery{Workflow: "daily-page-audit"})
	if err != nil {
		t.Fatalf("ListRunsQuery: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("过滤后应 3 行: %d", len(rows))
	}
	for _, r := range rows {
		if r.Workflow != "daily-page-audit" {
			t.Fatalf("混入他 workflow 行: %+v", r)
		}
	}
	// 瘦投影：history_json 不回读。
	slim, err := store.ListRunsQuery(runtimestore.RunQuery{Workflow: "daily-page-audit", Slim: true})
	if err != nil {
		t.Fatalf("ListRunsQuery slim: %v", err)
	}
	for _, r := range slim {
		if r.HistoryJSON != "" {
			t.Fatalf("slim 行不应带 history_json: %+v", r)
		}
	}
	// 反向页：before=40 降序取 2 条（daily 行=10/30/50 → <40 的 10/30），Cursor=页尾最小 run。
	before, err := store.ListRunsQuery(runtimestore.RunQuery{Workflow: "daily-page-audit", Before: 40, Limit: 2})
	if err != nil {
		t.Fatalf("ListRunsQuery before: %v", err)
	}
	if len(before) != 2 || before[0].Run != 30 || before[1].Run != 10 {
		t.Fatalf("反向页应降序 [30,10]: %+v", before)
	}
	if before[1].Cursor != 10 {
		t.Fatalf("反向页页尾 Cursor 应=10: %+v", before)
	}
}

func Test313RunsFaceWorkflowFilterSlimBefore(t *testing.T) {
	store := seed313Store(t)
	ts := httptest.NewServer(New(&scheme.Scheme{}, nil, nil, nil, workflow.NewTriggerHub(nil), workflow.NewRunLog(nil), nil, nil, nil,
		WithRunRecordStore(store)))
	defer ts.Close()

	// 服务端过滤 + 默认瘦投影：只回本 workflow 行，重载荷键缺席，slim 代际判别器在。
	code, page := get(t, ts, "/v1/workflows/runs?source=store&workflow=daily-page-audit&limit=50")
	if code != 200 {
		t.Fatalf("过滤读面应 200，得 %d", code)
	}
	if n, _ := page["count"].(float64); n != 3 {
		t.Fatalf("过滤后 count 应 3: %v", page["count"])
	}
	if v, _ := page["slim"].(bool); !v {
		t.Fatalf("默认读面应为瘦投影（slim=true）")
	}
	runItems, _ := page["runs"].([]any)
	for _, it := range runItems {
		m, _ := it.(map[string]any)
		for _, heavy := range []string{"history", "llmSnapshots", "rawSessions", "interventions", "nodeArtifacts", "relations"} {
			if _, ok := m[heavy]; ok {
				t.Fatalf("瘦投影列表不应带重载荷键 %s: %v", heavy, m)
			}
		}
	}
	// full=1 显式回全量词形（llmSnapshots 侧车随行）。
	_, fullPage := get(t, ts, "/v1/workflows/runs?source=store&workflow=daily-page-audit&limit=50&full=1")
	fullItems, _ := fullPage["runs"].([]any)
	found := false
	for _, it := range fullItems {
		if m, ok := it.(map[string]any); ok {
			if _, ok := m["llmSnapshots"]; ok {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("full=1 词形应带 llmSnapshots 侧车")
	}
	// 反向真分页：before=60&limit=2 降序 [50,30]，hasMore=true，next=30；下页 before=30 → [10]，hasMore=false。
	code, p1 := get(t, ts, "/v1/workflows/runs?source=store&workflow=daily-page-audit&before=60&limit=2")
	if code != 200 {
		t.Fatalf("before 读面应 200，得 %d", code)
	}
	if n, _ := p1["count"].(float64); n != 2 {
		t.Fatalf("before 页 count 应 2: %v", p1["count"])
	}
	if h, _ := p1["hasMore"].(bool); !h {
		t.Fatalf("before 页应 hasMore=true: %v", p1["hasMore"])
	}
	if nx, _ := p1["next"].(float64); nx != 30 {
		t.Fatalf("before 页 next 应=30: %v", p1["next"])
	}
	_, p2 := get(t, ts, "/v1/workflows/runs?source=store&workflow=daily-page-audit&before=10&limit=2")
	if h, _ := p2["hasMore"].(bool); h {
		t.Fatalf("最早页应 hasMore=false")
	}
	if n, _ := p2["count"].(float64); n != 0 {
		t.Fatalf("before=10 页应空（10 为最早）: %v", p2["count"])
	}
	// 非法 before=显式 400。
	if code, _ := get(t, ts, "/v1/workflows/runs?source=store&before=abc"); code != 400 {
		t.Fatalf("非法 before 应 400")
	}
}
