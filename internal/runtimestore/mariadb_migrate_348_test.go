// mariadb_migrate_348_test.go —— issue #348：mariadb 升列迁移验收。存量 mariadb 库
// （rt_run_records 缺 title 列）在 Open 时应被幂等升列补齐——先建表→DROP COLUMN 模拟
// 存量库→重开验证 SELECT title 可用且二次 Open 幂等。CORE_SYSTEM_TEST_MARIADB_DSN
// 未注入时跳过（同 mariadb_dual_test 口径）。
package runtimestore

import (
	"os"
	"strings"
	"testing"
)

func TestIssue348MariaDBTitleMigrate(t *testing.T) {
	dsn := os.Getenv("CORE_SYSTEM_TEST_MARIADB_DSN")
	if dsn == "" {
		t.Skip("CORE_SYSTEM_TEST_MARIADB_DSN 未注入——无实例不造假后端")
	}
	// ① 首次 Open（全新建表，含 title）。
	db1, err := Open(MariaDBDriverName, dsn)
	if err != nil {
		t.Fatalf("Open(mariadb) #1: %v", err)
	}
	// ② 模拟存量库：删 title 列。
	if _, err := db1.(*SQLiteStore).db.Exec(`ALTER TABLE rt_run_records DROP COLUMN title`); err != nil {
		t.Fatalf("模拟存量库 DROP COLUMN title: %v", err)
	}
	_ = db1.Close()

	// ③ 重开：migrateMariaDB 应幂等升列补回 title。
	db2, err := Open(MariaDBDriverName, dsn)
	if err != nil {
		t.Fatalf("Open(mariadb) #2 升列: %v", err)
	}
	defer func() { _ = db2.Close() }()

	// ④ 写读面：AppendRun（含 title）→ ListRuns 投影。
	if err := db2.AppendRun(RunRow{Run: 348, Workflow: "wf", SpecSource: "spec", PhasesJSON: "[]", TransitionsJSON: "[]", Phase: "p1", Status: "running", BrakesJSON: "{}", Title: "t348", HistoryJSON: "[]", TriggerSeq: 1, EventID: "e348", Type: "T", DedupKey: "d", Route: "r", Owner: "o", Target: "t", Involved: "i", StartedAt: "st", SessionID: "sess"}); err != nil {
		t.Fatalf("AppendRun(含 title): %v", err)
	}
	runs, err := db2.ListRuns(10, 0)
	if err != nil || len(runs) != 1 || runs[0].Title != "t348" {
		t.Fatalf("ListRuns: n=%d err=%v runs=%+v", len(runs), err, runs)
	}

	// ⑤ 二次 Open 幂等（duplicate column 容忍，不报错）。
	db3, err := Open(MariaDBDriverName, dsn)
	if err != nil {
		t.Fatalf("Open(mariadb) #3 幂等: %v", err)
	}
	if _, err := db3.(*SQLiteStore).db.Exec(`ALTER TABLE rt_run_records ADD COLUMN title VARCHAR(1024) NOT NULL DEFAULT ''`); err == nil {
		t.Fatalf("预期 1060 duplicate column，实际无错")
	} else if !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		t.Fatalf("预期 1060 duplicate column，实际: %v", err)
	}
	_ = db3.Close()
}
