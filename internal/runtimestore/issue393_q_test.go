// issue393_q_test.go —— issue #393 运行记录搜索恒 0 条回归：RunQuery.Q 搜索词下推
// （workflow 名/run 号/title/involved 全库匹配，不再受前端窗口限制）——SQLite 与 memory
// 双实现同词形。
package runtimestore

import (
	"path/filepath"
	"testing"
	"time"
)

func seedQRuns(t *testing.T, s Store) {
	t.Helper()
	base := time.Date(2026, 12, 9, 2, 0, 0, 0, time.UTC)
	for i, r := range []RunRow{
		{Run: 29768, Workflow: "daily-page-audit", Status: "converged", Title: "页面审计", Involved: "Workflow/global/daily-page-audit", EventID: "ev-1", DedupKey: "dk-1"},
		{Run: 29776, Workflow: "bug-lifecycle", Status: "failed", Title: "修 bug", Involved: "Repository/global/core_system#391", EventID: "ev-2", DedupKey: "dk-2"},
		{Run: 30001, Workflow: "deploy-watch", Status: "running", Title: "发布观察", Involved: "Workflow/global/deploy-watch", EventID: "ev-3", DedupKey: "dk-3"},
	} {
		r.StartedAt = base.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano)
		if err := s.AppendRun(r); err != nil {
			t.Fatalf("seed run %d: %v", r.Run, err)
		}
	}
}

func TestListRunsQueryQWorkflowName(t *testing.T) {
	for _, drv := range []string{"sqlite", "memory"} {
		var s Store
		var err error
		if drv == "sqlite" {
			s, err = Open("sqlite", filepath.Join(t.TempDir(), "rt.db"))
		} else {
			s, err = Open("memory", "")
		}
		if err != nil {
			t.Fatalf("%s open: %v", drv, err)
		}
		defer s.Close()
		seedQRuns(t, s)
		// workflow 名命中（窗口 limit=1 之外也按 Q 过滤——不因窗口截断恒 0 条）。
		rows, err := s.ListRunsQuery(RunQuery{Q: "daily-page-audit", Limit: 1, Slim: true})
		if err != nil {
			t.Fatalf("%s workflow 搜索: %v", drv, err)
		}
		if len(rows) != 1 || rows[0].Run != 29768 {
			t.Fatalf("%s workflow 名搜索不符: %+v", drv, rows)
		}
		// run 号词形直接命中。
		rows, err = s.ListRunsQuery(RunQuery{Q: "29768", Limit: 10, Slim: true})
		if err != nil {
			t.Fatalf("%s run 号搜索: %v", drv, err)
		}
		if len(rows) != 1 || rows[0].Run != 29768 {
			t.Fatalf("%s run 号搜索不符: %+v", drv, rows)
		}
		// involved 锚命中。
		rows, err = s.ListRunsQuery(RunQuery{Q: "core_system#391", Limit: 10, Slim: true})
		if err != nil {
			t.Fatalf("%s involved 搜索: %v", drv, err)
		}
		if len(rows) != 1 || rows[0].Run != 29776 {
			t.Fatalf("%s involved 搜索不符: %+v", drv, rows)
		}
		// 不匹配词=零行（诚实空，不是全表）。
		rows, err = s.ListRunsQuery(RunQuery{Q: "no-such-word", Limit: 10, Slim: true})
		if err != nil {
			t.Fatalf("%s 不匹配词搜索: %v", drv, err)
		}
		if len(rows) != 0 {
			t.Fatalf("%s 不匹配词应零行: %+v", drv, rows)
		}
		// 空词=全量口径不变。
		rows, err = s.ListRunsQuery(RunQuery{Limit: 10, Slim: true})
		if err != nil {
			t.Fatalf("%s 空词: %v", drv, err)
		}
		if len(rows) != 3 {
			t.Fatalf("%s 空词应全量 3 行: %d", drv, len(rows))
		}
	}
}
