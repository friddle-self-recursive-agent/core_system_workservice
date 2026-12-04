// sqlite_search_test.go —— 正文命中检索（反向关联文档 leg 的 SQLite 实现）：
// ①分母/分子两份账（scanned/matched）与明细同源；②limit 截断不改变 matched；
// ③空 needle=零命中（不把空串当通配）。
package repository

import (
	"context"
	"strings"
	"testing"
)

func TestSQLiteSearchContent(t *testing.T) {
	r, _ := newSQLiteRepo(t)
	ctx := context.Background()
	key := "Task/global/req-approval-bind-user-feishu"
	if _, _, err := r.Write(ctx, &Object{Kind: "Agent", Scope: "global", Name: "a1",
		Content: agentYAML("a1", "\n  note: 关联 "+key)}, "tester", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Write(ctx, &Object{Kind: "Agent", Scope: "global", Name: "a2",
		Content: agentYAML("a2", "\n  note: 无关")}, "tester", ""); err != nil {
		t.Fatal(err)
	}

	rows, scanned, matched, kinds, err := r.SearchContent(ctx, key, 10)
	if err != nil {
		t.Fatal(err)
	}
	if scanned != 2 || matched != 1 || len(rows) != 1 || rows[0].Name != "a1" || kinds["Agent"] != 1 {
		t.Fatalf("检索账异常: scanned=%d matched=%d rows=%v", scanned, matched, rows)
	}
	if !strings.Contains(string(rows[0].Content), key) {
		t.Fatalf("命中行正文应含键: %q", rows[0].Content)
	}

	// limit 只截明细，不改 matched（规模账不受分页影响）。
	rows, scanned, matched, kinds, err = r.SearchContent(ctx, key, 1)
	if err != nil || len(rows) != 1 || scanned != 2 || matched != 1 || kinds["Agent"] != 1 {
		t.Fatalf("limit=1: rows=%d scanned=%d matched=%d err=%v", len(rows), scanned, matched, err)
	}

	rows, scanned, matched, kinds, err = r.SearchContent(ctx, "", 10)
	if err != nil || rows != nil || scanned != 0 || matched != 0 || len(kinds) != 0 {
		t.Fatalf("空 needle 应零命中: rows=%v scanned=%d matched=%d err=%v", rows, scanned, matched, err)
	}
}
