package repository

import (
	"context"
	"testing"
)

// #217 session_writeback 结构化改动账（filesTouched/verdict/lessons）：
// 回写含三词 → 读回同词（改动账=结构化行不再是纯文字结论）；既有 DB 升列幂等；
// lessons 按 repo 键聚合去重上限 10（仓级教训跨 issue 复用）。
func TestSessionWritebackStructuredLedger(t *testing.T) {
	r, _ := newSQLiteRepo(t)
	ctx := context.Background()
	wb := SessionWriteback{
		Resource: "core_system_workservice", Subject: "service-session", SessionID: "s-217",
		Mode: "rule-default", Verdict: "done",
		FilesTouched: []string{"internal/repository/session_config.go", "cmd/cored/agentctx.go"},
		Lessons:      []string{"build 前先 go mod tidy", " worktree 内先补符号链接 ", ""},
	}
	if err := r.AppendSessionWriteback(ctx, wb); err != nil {
		t.Fatalf("append: %v", err)
	}
	rows, err := r.LastSessionWritebacks(ctx, 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows n=%d err=%v", len(rows), err)
	}
	got := rows[0]
	if got.Verdict != "done" {
		t.Fatalf("verdict 未落账: %+v", got)
	}
	if len(got.FilesTouched) != 2 || got.FilesTouched[0] != "internal/repository/session_config.go" {
		t.Fatalf("filesTouched 未落账: %+v", got.FilesTouched)
	}
	if len(got.Lessons) != 2 { // 空项剔除+trim（lessons 清洗=脏词不入账）
		t.Fatalf("lessons 清洗不符（2 条真词）: %+v", got.Lessons)
	}
	if got.RepoOf() != "core_system_workservice" {
		t.Fatalf("repo 键解析不符: %q", got.RepoOf())
	}
	// 文档级 Resource=<repo>/<path> 词形 repo 键=首段（与过滤词域同源）
	if (SessionWriteback{Resource: "core_design/concepts/session.md"}).RepoOf() != "core_design" {
		t.Fatalf("doc 级 repo 键不符")
	}
}

// #217 既有 DB 升列：无三列旧库（手工建旧词形表）经 ensure 幂等补列，旧行读回=零值诚实缺席。
func TestSessionWritebackLegacyDBUpgrade(t *testing.T) {
	r, _ := newSQLiteRepo(t)
	ctx := context.Background()
	// 模拟旧库：先按旧词形重建表（ensure 已建新词形——DROP IF EXISTS 容忍首建缺席）。
	if _, err := r.db.Exec(`DROP TABLE IF EXISTS session_writeback`); err != nil {
		t.Fatalf("drop: %v", err)
	}
	const legacy = `CREATE TABLE session_writeback (
		id INTEGER PRIMARY KEY AUTOINCREMENT, at TEXT NOT NULL, resource TEXT NOT NULL,
		subject TEXT NOT NULL DEFAULT '', session_id TEXT NOT NULL DEFAULT '',
		mode TEXT NOT NULL DEFAULT 'rule-default', importance_delta INTEGER NOT NULL DEFAULT 0,
		tags_added TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '')`
	if _, err := r.db.Exec(legacy); err != nil {
		t.Fatalf("legacy ddl: %v", err)
	}
	if _, err := r.db.Exec(`INSERT INTO session_writeback (at, resource) VALUES ('2026-11-30T00:00:00Z', 'legacy/row')`); err != nil {
		t.Fatalf("legacy insert: %v", err)
	}
	rows, err := r.LastSessionWritebacks(ctx, 10) // ensure 路径触发升列
	if err != nil || len(rows) != 1 {
		t.Fatalf("升级后读回 n=%d err=%v", len(rows), err)
	}
	if rows[0].Verdict != "" || len(rows[0].FilesTouched) != 0 || len(rows[0].Lessons) != 0 {
		t.Fatalf("旧行应诚实缺席零值: %+v", rows[0])
	}
	// 新行照常全量落账（升列后写侧在位）
	if err := r.AppendSessionWriteback(ctx, SessionWriteback{Resource: "r2", Verdict: "blocked",
		FilesTouched: []string{"a.go"}, Lessons: []string{"l1"}}); err != nil {
		t.Fatalf("append after upgrade: %v", err)
	}
	rows, _ = r.LastSessionWritebacks(ctx, 10)
	if rows[0].Verdict != "blocked" || len(rows[0].FilesTouched) != 1 {
		t.Fatalf("升列后新行不全: %+v", rows[0])
	}
}

// #217 lessons 按 repo 键聚合：跨行去重保序（新→旧首见保留）、每仓上限 10、跨仓不串账。
func TestAggregateLessonsByRepo(t *testing.T) {
	mk := func(repo, note string, lessons ...string) SessionWriteback {
		return SessionWriteback{Resource: repo + "/x.md", Note: note, Lessons: lessons}
	}
	rows := []SessionWriteback{
		mk("repoA", "new", "a1", "a2"),
		mk("repoB", "b", "b1"),
		mk("repoA", "dup", "a1", "a3"), // a1 重复=保留首见（新→旧）
		mk("repoA", "older", "a4"),
	}
	got := AggregateLessonsByRepo(rows)
	if len(got["repoA"]) != 4 {
		t.Fatalf("repoA 聚合不符（a1 去重）: %v", got["repoA"])
	}
	if got["repoA"][0] != "a1" || got["repoA"][3] != "a4" {
		t.Fatalf("repoA 序不符: %v", got["repoA"])
	}
	if len(got["repoB"]) != 1 || got["repoB"][0] != "b1" {
		t.Fatalf("repoB 不符: %v", got["repoB"])
	}
	// 上限 10
	var many []SessionWriteback
	for i := 0; i < 15; i++ {
		many = append(many, mk("repoC", "", "l"+string(rune('a'+i))))
	}
	gotC := AggregateLessonsByRepo(many)
	if len(gotC["repoC"]) != 10 {
		t.Fatalf("上限 10: %d", len(gotC["repoC"]))
	}
	// 空行/空 lessons 不入
	if _, ok := AggregateLessonsByRepo([]SessionWriteback{{Resource: "r", Lessons: nil}})["r"]; ok {
		t.Fatal("零 lessons 不应入聚合")
	}
}
