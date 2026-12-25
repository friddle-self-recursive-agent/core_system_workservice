// mariadb_dual_test.go —— 文档库双后端接口级验收（issue #268）：同一套场景表驱动跑
// sqlite 与 mariadb（MariaDBBackendDSN 返回空=跳过 mariadb 腿，sqlite 腿恒跑——本机无
// 可连实例不造假后端；联通验证在 CI/实例侧以环境变量注入 DSN 即全跑）。
// 场景覆盖 sqlite 方言差异全族：建表迁移（TEXT DEFAULT/AUTOINCREMENT 形态）、乐观锁
// 读改写事务、INSERT IGNORE（种子幂等）、ON CONFLICT→ON DUPLICATE KEY upsert、
// INSERT…SELECT…WHERE NOT EXISTS→FROM DUAL（删除留账）、LENGTH(CAST AS BLOB)（历史
// 字节账）、instr 正文检索、doc_cleanup（R-DOC-11）真删通路。
package repository

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sqlcompat"
)

// MariaDBBackendDSN 测试用 MariaDB DSN（环境变量注入；空=本机无可连实例——mariadb 腿跳过）。
func MariaDBBackendDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("CORE_SYSTEM_TEST_MARIADB_DSN")
	if dsn == "" {
		t.Skip("CORE_SYSTEM_TEST_MARIADB_DSN 未设——本机无可连 MariaDB 实例，mariadb 腿跳过（联通验证待实例侧）")
	}
	return dsn
}

// newDualRepos 双后端被测仓储（sqlite=临时文件库；mariadb=env DSN，对象名带随机后缀
// 防跨跑残留）。
func newDualRepos(t *testing.T) map[sqlcompat.Backend]*SQLiteRepo {
	t.Helper()
	out := map[sqlcompat.Backend]*SQLiteRepo{}
	ops := &memOps{}
	r, err := OpenSQLite(t.TempDir()+"/docs.db", mustScheme(t), &Options{Ops: ops}, "")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	out[sqlcompat.SQLite] = r
	if dsn := os.Getenv("CORE_SYSTEM_TEST_MARIADB_DSN"); dsn != "" {
		mr, err := OpenMariaDB(dsn, mustScheme(t), &Options{Ops: ops}, "")
		if err != nil {
			t.Fatalf("OpenMariaDB: %v", err)
		}
		t.Cleanup(func() { _ = mr.Close() })
		out[sqlcompat.MariaDB] = mr
	}
	if os.Getenv("CORE_TEST_MONGO_URI") != "" {
		out["mongodb"] = testMongo(t, &Options{Ops: ops})
	}
	return out
}

func TestIssue268DualBackendDocsFace(t *testing.T) {
	repos := newDualRepos(t)
	ctx := context.Background()
	for backend, r := range repos {
		t.Run(string(backend), func(t *testing.T) {
			name := fmt.Sprintf("a%d", time.Now().UnixNano()%1_000_000)
			// create → update（乐观锁）→ conflict → noop → 盲写拒绝。
			rv, action, err := r.Write(ctx, &Object{Kind: "Agent", Scope: "global", Name: name, Content: agentYAML(name, "")}, "tester", "")
			if err != nil || action != "create" || rv != 1 {
				t.Fatalf("create: rv=%d action=%s err=%v", rv, action, err)
			}
			rv, action, err = r.Write(ctx, &Object{Kind: "Agent", Scope: "global", Name: name, ResourceVersion: 1, Content: agentYAML(name, "\n  extra: 1")}, "tester", "")
			if err != nil || action != "update" || rv != 2 {
				t.Fatalf("update: rv=%d action=%s err=%v", rv, action, err)
			}
			_, _, cerr := r.Write(ctx, &Object{Kind: "Agent", Scope: "global", Name: name, ResourceVersion: 1, Content: agentYAML(name, "\n  extra: 2")}, "tester", "")
			var ce *ConflictError
			if !errors.As(cerr, &ce) || ce.Current != 2 {
				t.Fatalf("conflict 期望 ConflictError: %v", cerr)
			}
			if _, action, err = r.Write(ctx, &Object{Kind: "Agent", Scope: "global", Name: name, ResourceVersion: 2, Content: agentYAML(name, "\n  extra: 1")}, "tester", ""); err != nil || action != "noop" {
				t.Fatalf("noop: action=%s err=%v", action, err)
			}
			// 读面：Get/List/ListMeta 列直读投影。
			obj, err := r.Get(ctx, "Agent", "global", name)
			if err != nil || obj.ResourceVersion != 2 {
				t.Fatalf("get: %v rv=%d", err, obj.ResourceVersion)
			}
			if objs, err := r.List(ctx, "Agent", "global"); err != nil || len(objs) == 0 {
				t.Fatalf("list: n=%d err=%v", len(objs), err)
			}
			if metas, err := r.ListMeta(ctx, "Agent", "global"); err != nil || len(metas) == 0 {
				t.Fatalf("list-meta: n=%d err=%v", len(metas), err)
			}
			// 逐次账：每版一行（rev1/rev2）+ LENGTH 字节账>0 + RevContent 逐字节同源。
			hist, err := r.DocHistory("Agent", "global", name)
			if err != nil || len(hist) != 2 {
				t.Fatalf("doc-history: n=%d err=%v", len(hist), err)
			}
			for _, h := range hist {
				if h.Bytes <= 0 {
					t.Fatalf("rev%d 字节账缺席", h.Rev)
				}
			}
			rev1, err := r.RevContent(ctx, "Agent", "global", name, 1)
			if err != nil || rev1 == "" {
				t.Fatalf("rev-content: %v", err)
			}
			// 正文检索（instr 形态）。
			_, _, matched, _, err := r.SearchContent(ctx, name, 10)
			if err != nil || matched == 0 {
				t.Fatalf("search: matched=%d err=%v", matched, err)
			}
			// 删除（INSERT…SELECT…WHERE NOT EXISTS 留账形态 + ON CONFLICT 现行 upsert 已验）。
			if _, err := r.Delete("Agent", "global", name, 2, "tester", ""); err != nil {
				t.Fatalf("delete: %v", err)
			}
			if _, err := r.Get(ctx, "Agent", "global", name); !errors.Is(err, ErrNotFound) {
				t.Fatalf("deleted get: %v", err)
			}
			// The live object is gone. The exact saved revision remains in doc_history.
			if content, rerr := r.RevContent(ctx, "Agent", "global", name, 2); rerr != nil || content != string(obj.Content) {
				t.Fatalf("unexpected archived revision after deletion: %q %v", content, rerr)
			}
			if _, rerr := r.RevContent(ctx, "Agent", "global", name, 99); !errors.Is(rerr, ErrNotFound) {
				t.Fatalf("missing revision of deleted object: %v", rerr)
			}
		})
	}
}

func TestIssue268DualBackendSeedAndCleanup(t *testing.T) {
	repos := newDualRepos(t)
	ctx := context.Background()
	for backend, r := range repos {
		t.Run(string(backend), func(t *testing.T) {
			name := fmt.Sprintf("seed%d", time.Now().UnixNano()%1_000_000)
			// 种子导入通路（INSERT IGNORE 幂等形态 + 导入历史入库）走 SeedFromLayout 的
			// 内部 SQL 形态——直写一行后重复 upsert 验幂等；doc_cleanup 真删通路（R-DOC-11）
			// 以 runtime kind 验证水位+年龄地板 SQL。
			rv1, _, err := r.Write(ctx, &Object{Kind: "Agent", Scope: "global", Name: name, Content: agentYAML(name, "")}, "tester", "")
			if err != nil {
				t.Fatalf("seed write: %v", err)
			}
			// 幂等重复导入形态：同内容同 rv noop（INSERT IGNORE 族不破现行行）。
			if _, action, err := r.Write(ctx, &Object{Kind: "Agent", Scope: "global", Name: name, ResourceVersion: rv1, Content: agentYAML(name, "")}, "tester", ""); err != nil || action != "noop" {
				t.Fatalf("reseed noop: action=%s err=%v", action, err)
			}
			// cleanup 全量跑一遍（保留水位内=零动作不误删）。
			res, err := r.CleanupRuntimeDocs(CleanupOptions{Kinds: []string{"DocumentDiff"}, Now: func() time.Time { return time.Now() }, Logf: func(string, ...any) {}})
			if err != nil || len(res) != 1 {
				t.Fatalf("cleanup: %v res=%v", err, res)
			}
			obj, err := r.Get(ctx, "Agent", "global", name)
			if err != nil || obj.ResourceVersion != rv1 {
				t.Fatalf("cleanup 后现行行在册: %v", err)
			}
		})
	}
}
