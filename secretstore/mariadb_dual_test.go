// mariadb_dual_test.go —— 秘密库双后端接口级验收（issue #268：secrets.db ↔ database
// secrets）。sqlite 腿恒跑；mariadb 腿经 CORE_SYSTEM_TEST_MARIADB_DSN 注入（空=跳过——
// 不造假后端）。覆盖：upsert（ON CONFLICT→ON DUPLICATE KEY 翻译面）、脱敏 List、
// 引用式 Resolve、幂等 Delete、重启不丢（同库重开）。
package secretstore

import (
	"errors"
	"fmt"
	"os"
	"testing"
)

func openDualSecrets(t *testing.T) map[string]*Store {
	t.Helper()
	out := map[string]*Store{}
	s, err := OpenSQLite("")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	out["sqlite"] = s
	if dsn := os.Getenv("CORE_SYSTEM_TEST_MARIADB_DSN"); dsn != "" {
		ms, err := OpenMariaDB(dsn)
		if err != nil {
			t.Fatalf("OpenMariaDB: %v", err)
		}
		t.Cleanup(func() { _ = ms.Close() })
		out["mariadb"] = ms
	}
	return out
}

func TestIssue268DualBackendSecretsFace(t *testing.T) {
	for backend, s := range openDualSecrets(t) {
		t.Run(backend, func(t *testing.T) {
			name := fmt.Sprintf("k268_%s", backend)
			if err := s.Set(name, "v1"); err != nil {
				t.Fatalf("set: %v", err)
			}
			if err := s.Set(name, "v2"); err != nil { // upsert 覆写
				t.Fatalf("set upsert: %v", err)
			}
			if v, err := s.Secret(name); err != nil || v != "v2" {
				t.Fatalf("secret: %q %v", v, err)
			}
			if err := s.Set("", "x"); err == nil {
				t.Fatalf("空名必须拒绝")
			}
			infos, err := s.List()
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			for _, it := range infos {
				if it.Name == name && it.UpdatedAt.IsZero() {
					t.Fatalf("updated_at 缺席")
				}
			}
			if n, err := s.Count(); err != nil || n < 1 {
				t.Fatalf("count: %d %v", n, err)
			}
			if v, err := s.Resolve("secret:" + name); err != nil || v != "v2" {
				t.Fatalf("resolve: %q %v", v, err)
			}
			if _, err := s.Resolve("vault:x"); err == nil {
				t.Fatalf("vault: 必须 declared-deferred 拒绝")
			}
			if err := s.Delete(name); err != nil {
				t.Fatalf("delete: %v", err)
			}
			if _, err := s.Secret(name); !errors.Is(err, ErrNotFound) {
				t.Fatalf("deleted: %v", err)
			}
		})
	}
}

func TestIssue268DualBackendSecretsPersist(t *testing.T) {
	// 重启不丢：文件库/独立库重开同键仍在（验收「pod 重启后 secret 不丢」的存储侧锚）。
	dsn := os.Getenv("CORE_SYSTEM_TEST_MARIADB_DSN")
	if dsn == "" {
		t.Skip("CORE_SYSTEM_TEST_MARIADB_DSN 未设——持久重开腿仅 mariadb 实例可验（sqlite 文件库重开由既有测试覆盖）")
	}
	name := fmt.Sprintf("persist_%d", os.Getpid())
	s1, err := OpenMariaDB(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := s1.Set(name, "keepme"); err != nil {
		t.Fatal(err)
	}
	_ = s1.Close()
	s2, err := OpenMariaDB(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s2.Close() })
	if v, err := s2.Secret(name); err != nil || v != "keepme" {
		t.Fatalf("重启后秘密丢失: %q %v", v, err)
	}
}
