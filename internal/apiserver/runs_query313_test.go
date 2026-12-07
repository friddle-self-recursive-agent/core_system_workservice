// runs_query313_test.go —— #313 workflow 详情页加载性能回归锚：
//   - store 下推查询 ListRunsQuery：workflow 维过滤 + 瘦投影（SQLite/Memory 双实现同语义）；
//   - /v1/workflows/runs?source=store&workflow=&limit=：服务端过滤 + 默认瘦投影词形
//     （history/llmSnapshots/rawSessions 等重载荷不在列表——详情按需走单 run trace 面）；
//   - before=N 反向真分页：降序页 + hasMore/next（「加载更早」不再 since 盲翻）。
package apiserver

import (
	"encoding/json"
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

// runs338Fake #338 内存环替身（在途 run 热覆盖合证——终态不参与，环只贡献在途词形）。
type runs338Fake struct{ st workflow.RunState }

func (f *runs338Fake) State() workflow.RunState { return f.st }

// Test338DefaultPathSlimFiltersVolume —— #338 回归锚：默认路径（无 source）= store 瘦分页
// 等价 ∪ 内存环在途覆盖：
//   - pageSize/run/workflow/status 过滤在默认路径同样下推生效（过滤后集合不含锚外 run）；
//   - 默认词形瘦投影（history 等重载荷词形不出——168MB 量级必须被体积断言拦住）；
//   - full=1 显式才回全量脂词形（history 词形在）。
func Test338DefaultPathSlimFiltersVolume(t *testing.T) {
	store := seed313Store(t)
	runs := &runs338Fake{st: workflow.RunState{Runs: []workflow.RunRecord{{
		Run: 99, Workflow: "other-wf", Phase: "Executing", Status: "running",
	}}}}
	ts := httptest.NewServer(New(&scheme.Scheme{}, nil, nil, nil, workflow.NewTriggerHub(nil), runs, nil, nil, nil,
		WithRunRecordStore(store)))
	defer ts.Close()

	// ① 默认路径瘦词形 + 体积锚：pageSize=20 全库也必须 <1MB（回归前=168MB 量级）。
	code, page := get(t, ts, "/v1/workflows/runs?pageSize=20")
	if code != 200 {
		t.Fatalf("默认读面应 200，得 %d", code)
	}
	if v, _ := page["slim"].(bool); !v {
		t.Fatalf("默认读面应为瘦投影（slim=true）")
	}
	for _, it := range page["runs"].([]any) {
		m, _ := it.(map[string]any)
		for _, heavy := range []string{"history", "llmSnapshots", "rawSessions", "interventions", "nodeArtifacts", "relations"} {
			if _, ok := m[heavy]; ok {
				t.Fatalf("默认瘦词形不应带重载荷键 %s: %v", heavy, m)
			}
		}
	}
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if len(raw) >= 1<<20 {
		t.Fatalf("pageSize=20 瘦响应应 <1MB，得 %d 字节", len(raw))
	}
	// 内存环在途覆盖：store 全为 converged，在途 run=99 必须在列（环在途价值保留）。
	sawInflight := false
	for _, it := range page["runs"].([]any) {
		if m, _ := it.(map[string]any); m != nil && m["run"].(float64) == 99 {
			sawInflight = true
		}
	}
	if !sawInflight {
		t.Fatalf("默认读面应含内存环在途 run=99（在途热覆盖）")
	}

	// ② workflow 维过滤：过滤后集合不含锚外 run（在途 other-wf 也被同维过滤）。
	_, wfp := get(t, ts, "/v1/workflows/runs?workflow=daily-page-audit&pageSize=20")
	for _, it := range wfp["runs"].([]any) {
		m, _ := it.(map[string]any)
		if m["workflow"] != "daily-page-audit" {
			t.Fatalf("workflow 过滤混入锚外 run: %v", m)
		}
		if n, _ := m["run"].(float64); n == 99 {
			t.Fatalf("workflow 过滤不应含在途锚外 run=99")
		}
	}

	// ③ run 维过滤：按号下推（行级现读词形）。
	_, rp := get(t, ts, "/v1/workflows/runs?run=10")
	if n, _ := rp["count"].(float64); n != 1 {
		t.Fatalf("run=10 过滤应 1 行: %v", rp["count"])
	}

	// ④ status 维过滤：status=running 只回在途环行。
	_, sp := get(t, ts, "/v1/workflows/runs?status=running")
	if n, _ := sp["count"].(float64); n != 1 {
		t.Fatalf("status=running 应 1 行（在途 run=99）: %v", sp["count"])
	}

	// ⑤ full=1 显式才回全量脂词形（history 词形在；默认词形已证 history 词形缺席）。
	code, _ = get(t, ts, "/v1/workflows/runs?full=1")
	if code != 200 {
		t.Fatalf("full=1 读面应 200，得 %d", code)
	}
	_, fp := get(t, ts, "/v1/workflows/runs?full=1")
	if _, ok := fp["slim"].(bool); ok {
		t.Fatalf("full=1 词形不应带 slim 判别器")
	}
	fullRuns, _ := fp["runs"].([]any)
	if len(fullRuns) == 0 {
		t.Fatalf("full=1 应有行")
	}
	if _, ok := fullRuns[0].(map[string]any)["history"]; !ok {
		t.Fatalf("full=1 词形应带 history 键（全量脂面）")
	}
}
