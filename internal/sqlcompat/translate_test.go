// translate_test.go —— sqlite→MariaDB 词形翻译规则族单元测试（issue #268：规则单点可测，
// 新词形入族先补本表）。用例直投既有存储实现里实际出现的 DML 词形（逐条对账口径见
// sqlcompat.go translate 注释）。
package sqlcompat

import "testing"

func TestSQLitePassthrough(t *testing.T) {
	q := `INSERT OR IGNORE INTO rt_wake_records (wake, agent) VALUES (?, ?)`
	if got := SQL(SQLite, q); got != q {
		t.Fatalf("sqlite 后端必须原样透传（既有行为零翻转）：got %q", got)
	}
}

func TestTranslate(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{
			name: "insert-or-ignore",
			in:   `INSERT OR IGNORE INTO rt_dispatch_records (seq, agent) VALUES (?, ?)`,
			want: `INSERT IGNORE INTO rt_dispatch_records (seq, agent) VALUES (?, ?)`,
		},
		{
			name: "insert-or-replace",
			in:   `INSERT OR REPLACE INTO rt_timer_states (timer_key, last_fire) VALUES (?, ?)`,
			want: `REPLACE INTO rt_timer_states (timer_key, last_fire) VALUES (?, ?)`,
		},
		{
			name: "upsert-doc",
			in: `INSERT INTO doc (kind, scope, name, content, resource_version, updated_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (kind, scope, name) DO UPDATE SET
	content=excluded.content, resource_version=excluded.resource_version, updated_at=excluded.updated_at`,
			want: `INSERT INTO doc (kind, scope, name, content, resource_version, updated_at)
VALUES (?, ?, ?, ?, ?, ?) ON DUPLICATE KEY UPDATE
	content=VALUES(content), resource_version=VALUES(resource_version), updated_at=VALUES(updated_at)`,
		},
		{
			name: "upsert-secret",
			in:   `INSERT INTO secret (name, value, updated_at) VALUES (?, ?, ?) ON CONFLICT (name) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
			want: `INSERT INTO secret (name, value, updated_at) VALUES (?, ?, ?) ON DUPLICATE KEY UPDATE value=VALUES(value), updated_at=VALUES(updated_at)`,
		},
		{
			name: "on-conflict-do-nothing",
			in:   `INSERT INTO doc (kind, scope, name, content) VALUES (?, ?, ?, ?) ON CONFLICT (kind, scope, name) DO NOTHING`,
			want: `INSERT IGNORE INTO doc (kind, scope, name, content) VALUES (?, ?, ?, ?)`,
		},
		{
			name: "insert-select-not-exists-no-from",
			in: `INSERT INTO doc_history (kind, scope, name, rev, content, applied_at, field_manager)
SELECT ?, ?, ?, ?, ?, ?, ? WHERE NOT EXISTS
	(SELECT 1 FROM doc_history WHERE kind=? AND scope=? AND name=? AND rev=?)`,
			want: `INSERT INTO doc_history (kind, scope, name, rev, content, applied_at, field_manager)
SELECT ?, ?, ?, ?, ?, ?, ? FROM DUAL WHERE NOT EXISTS
	(SELECT 1 FROM doc_history WHERE kind=? AND scope=? AND name=? AND rev=?)`,
		},
		{
			name: "insert-select-with-from-untouched",
			in:   `INSERT INTO t SELECT a FROM other WHERE x=?`,
			want: `INSERT INTO t SELECT a FROM other WHERE x=?`,
		},
		{
			name: "length-cast-blob",
			in:   `SELECT rev, LENGTH(CAST(content AS BLOB)) FROM doc_history WHERE kind=?`,
			want: `SELECT rev, LENGTH(content) FROM doc_history WHERE kind=?`,
		},
		{
			name: "rowid-to-id",
			in:   `SELECT rowid, session_id FROM rt_intake_sessions WHERE rowid > ? ORDER BY rowid ASC`,
			want: `SELECT id, session_id FROM rt_intake_sessions WHERE id > ? ORDER BY id ASC`,
		},
		{
			name: "plain-select-untouched",
			in:   `SELECT content, resource_version FROM doc WHERE kind=? AND scope=? AND name=?`,
			want: `SELECT content, resource_version FROM doc WHERE kind=? AND scope=? AND name=?`,
		},
		{
			name: "instr-untouched",
			in:   `SELECT count(*) FROM doc WHERE instr(content, ?) > 0`,
			want: `SELECT count(*) FROM doc WHERE instr(content, ?) > 0`,
		},
		{
			name: "rowid-not-in-identifier",
			in:   `SELECT rowid_a, a_rowid FROM t`,
			want: `SELECT rowid_a, a_rowid FROM t`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := translate(tc.in); got != tc.want {
				t.Fatalf("翻译不符\n in=%q\ngot=%q\nwant=%q", tc.in, got, tc.want)
			}
		})
	}
}

func TestPerDatabase(t *testing.T) {
	cases := []struct{ base, target, want string }{
		{"cored:pw@tcp(mariadb.<ns>:3306)/docs", "ops", "cored:pw@tcp(mariadb.<ns>:3306)/ops"},
		{"cored:pw@tcp(mariadb.<ns>:3306)/docs?charset=utf8mb4", "secrets", "cored:pw@tcp(mariadb.<ns>:3306)/secrets?charset=utf8mb4"},
		{"cored:pw@tcp(mariadb.<ns>:3306)", "docs", "cored:pw@tcp(mariadb.<ns>:3306)/docs"},
	}
	for _, tc := range cases {
		got, err := PerDatabase(tc.base, tc.target)
		if err != nil || got != tc.want {
			t.Fatalf("PerDatabase(%q,%q)=%q,%v want %q", tc.base, tc.target, got, err, tc.want)
		}
	}
	for _, bad := range []string{"docs;drop", "a b", ""} {
		if _, err := PerDatabase("x@tcp(h)/docs", bad); err == nil {
			t.Fatalf("非法 database 名必须拒绝: %q", bad)
		}
	}
}

func TestPerDatabaseDSNPasswordSlashSafe(t *testing.T) {
	// 密码含 '/'：LastIndex '/' 兜底取尾段 database——密码段不被误改写。
	got, err := PerDatabase("cored:p/w@tcp(h:3306)/docs", "ops")
	if err != nil {
		t.Fatal(err)
	}
	want := "cored:p/w@tcp(h:3306)/ops"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
