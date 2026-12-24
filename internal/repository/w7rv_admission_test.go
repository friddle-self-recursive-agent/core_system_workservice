// w7rv_admission_test.go —— issue #104 验收：rv=0 首次写入放行 / rv>0 乐观锁原逻辑 /
// 已版本化 rv=0 盲写仍拒 / 未知 kind 拒绝 / 幂等 no-op / 出厂 Scheme 0→1→2 全链。
package repository

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// w7rvSeedRV0 模拟「出厂即入库」对象：doc 表存在但 resource_version=0、
// 正文无 rv 反写行（Scheme 单例同形——保护注释与镜像字节比对）。
func w7rvSeedRV0(t *testing.T, r *SQLiteRepo, kind, scope, name, content string) {
	t.Helper()
	if _, err := r.db.Exec(`INSERT INTO doc (kind, scope, name, content, resource_version, updated_at)
VALUES (?, ?, ?, ?, 0, ?)`, kind, scope, name, content, stampNow()); err != nil {
		t.Fatalf("seed rv=0 对象: %v", err)
	}
}

func TestW7RVAdmissionUnversionedFirstWriteThenOptimisticLock(t *testing.T) {
	r, ops := newSQLiteRepo(t)
	ctx := context.Background()
	w := NewRVAdmissionRepo(r)
	w7rvSeedRV0(t, r, "Scheme", "builtin", "test", testScheme)

	// ① rv=0：出厂对象首次写入放行，rv 0→1。
	first := strings.Replace(testScheme, "spec:\n", "spec:\n  # w7rv first write\n", 1)
	rv, action, err := w.Write(ctx, &Object{Kind: "Scheme", Scope: "builtin", Name: "test",
		Content: []byte(first)}, "w7rv:test", "issue104")
	if err != nil || action != "update" || rv != 1 {
		t.Fatalf("rv=0 首次写入: rv=%d action=%s err=%v", rv, action, err)
	}
	if got, err := r.GetRV(ctx, "Scheme", "builtin", "test"); err != nil || got != 1 {
		t.Fatalf("入库后权威 rv: %d err=%v", got, err)
	}
	cur, err := r.Get(ctx, "Scheme", "builtin", "test")
	if err != nil || !strings.Contains(string(cur.Content), "w7rv first write") {
		t.Fatalf("正文已更新: %v err=%v", cur, err)
	}

	// ② rv=1（真实读到的版本）→ 正常乐观锁 1→2；旧 rv=1 再写 → 409 现值不损。
	second := strings.Replace(first, "# w7rv first write", "# w7rv second write", 1)
	rv, action, err = w.Write(ctx, &Object{Kind: "Scheme", Scope: "builtin", Name: "test",
		ResourceVersion: 1, Content: []byte(second)}, "w7rv:test", "")
	if err != nil || action != "update" || rv != 2 {
		t.Fatalf("rv=1 更新: rv=%d action=%s err=%v", rv, action, err)
	}
	stale := strings.Replace(second, "# w7rv second write", "# w7rv stale write", 1)
	_, _, err = w.Write(ctx, &Object{Kind: "Scheme", Scope: "builtin", Name: "test",
		ResourceVersion: 1, Content: []byte(stale)}, "w7rv:test", "")
	var ce *ConflictError
	if !errors.As(err, &ce) || ce.Current != 2 || ce.Expected != 1 {
		t.Fatalf("陈旧 rv=1 冲突: err=%v", err)
	}
	got, _ := r.GetRV(ctx, "Scheme", "builtin", "test")
	if got != 2 {
		t.Fatalf("冲突后现值不损: rv=%d", got)
	}

	// ③ apply_log 留痕：首次写入 ok + 更新 ok + 冲突 conflict（写者/结果均可追）。
	results := ops.results()
	if len(results) != 3 || results[0] != "ok" || results[1] != "ok" || results[2] != "conflict" {
		t.Fatalf("apply_log 留痕序列: %v", results)
	}
}

func TestW7RVAdmissionBlindWriteOnVersionedObjectStillRejected(t *testing.T) {
	r, _ := newSQLiteRepo(t)
	ctx := context.Background()
	w := NewRVAdmissionRepo(r)
	if _, _, err := r.Write(ctx, &Object{Kind: "Agent", Scope: "global", Name: "a1",
		Content: agentYAML("a1", "")}, "w7rv:seed", ""); err != nil {
		t.Fatalf("seed versioned: %v", err)
	}
	// 库内 rv=1 + 请求 rv=0：既有盲写保护不因本修复放宽（400 ErrAlreadyExists）。
	_, _, err := w.Write(ctx, &Object{Kind: "Agent", Scope: "global", Name: "a1",
		Content: agentYAML("a1", "\n  extra: 1")}, "w7rv:test", "")
	if !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("已版本化对象盲写应拒: err=%v", err)
	}
}

func TestW7RVAdmissionUnknownKindAndIdempotent(t *testing.T) {
	r, ops := newSQLiteRepo(t)
	ctx := context.Background()
	w := NewRVAdmissionRepo(r)

	// 未知 kind：rv=0 也不放行（GetRV 的 scheme 闸门先于任何写）。
	_, _, err := w.Write(ctx, &Object{Kind: "Nope", Scope: "global", Name: "x",
		Content: agentYAML("x", "")}, "w7rv:test", "")
	if !errors.Is(err, ErrNotRegistered) {
		t.Fatalf("未知 kind 应拒: err=%v", err)
	}

	// 幂等：出厂 rv=0 对象携带与库内一致的内容 → noop，rv 不前进、零 ok 账。
	w7rvSeedRV0(t, r, "Agent", "global", "a0", string(agentYAML("a0", "")))
	rv, action, err := w.Write(ctx, &Object{Kind: "Agent", Scope: "global", Name: "a0",
		Content: agentYAML("a0", "")}, "w7rv:test", "")
	if err != nil || action != "noop" || rv != 0 {
		t.Fatalf("幂等 noop: rv=%d action=%s err=%v", rv, action, err)
	}
	if got, err := r.GetRV(ctx, "Agent", "global", "a0"); err != nil || got != 0 {
		t.Fatalf("noop 后 rv: %d err=%v", got, err)
	}
	if results := ops.results(); len(results) != 1 || results[0] != "noop" {
		t.Fatalf("noop 账: %v", results)
	}
}

func TestW7RVAdmitDecisionTable(t *testing.T) {
	cases := []struct {
		request, stored int64
		allow, first    bool
	}{
		{request: 0, stored: 0, allow: true, first: true},   // 出厂对象空隙：放行首次写入
		{request: 0, stored: 1, allow: false, first: false}, // 盲写保护不变
		{request: 1, stored: 0, allow: true, first: false},  // 原乐观锁：冲突由后端判
		{request: 1, stored: 1, allow: true, first: false},  // 原乐观锁：正常更新
		{request: 2, stored: 1, allow: true, first: false},  // 陈旧版本：后端冲突
	}
	for _, c := range cases {
		allow, first := w7rvAdmit(c.request, c.stored)
		if allow != c.allow || first != c.first {
			t.Fatalf("admit(%d,%d) = %v/%v, 要 %v/%v", c.request, c.stored, allow, first, c.allow, c.first)
		}
	}
}

func TestForkNeverUpdatesExistingObject(t *testing.T) {
	db, _ := newSQLiteRepo(t)
	w7rvSeedRV0(t, db, "Scheme", "builtin", "test", testScheme)
	guard := NewRVAdmissionRepo(db)
	if _, _, err := guard.Write(t.Context(), &Object{Kind: "Scheme", Scope: "builtin", Name: "test", CreateOnly: true, Content: []byte(testScheme + "\n# changed\n")}, "console:fork", ""); !errors.Is(err, ErrAlreadyExists) {
		t.Fatal(err)
	}
	if rv, _ := db.GetRV(t.Context(), "Scheme", "builtin", "test"); rv != 0 {
		t.Fatal(rv)
	}
	for _, store := range []Repository{guard, newRepo(t)} {
		o := &Object{Kind: "Agent", Scope: "global", Name: "standalone", CreateOnly: true, Content: agentYAML("standalone", "")}
		if _, action, err := store.Write(t.Context(), o, "console:fork", ""); err != nil || action != "create" {
			t.Fatal(err, action)
		}
		for _, extra := range []string{"", "\n  next: true"} {
			o.Content = agentYAML("standalone", extra)
			if _, _, err := store.Write(t.Context(), o, "console:fork", ""); !errors.Is(err, ErrAlreadyExists) {
				t.Fatal(err)
			}
		}
	}
}
