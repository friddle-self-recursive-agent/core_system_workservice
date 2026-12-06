// mariadb.go —— 秘密库 MariaDB 后端（issue #268：secrets.db ↔ database secrets 一一
// 对应）。同接口同语义：Set/Secret/List/Count/Resolve 全通；脱敏红线与单写者口径不变。
// 凭据值经 DSN 传输面走 MySQL 协议（部署侧建议 TLS：DSN tls=true/ skip-verify 按部署
// 决策——本层不代选）。DML upsert 词形经 sqlcompat 方言层翻译；DDL 显式 MariaDB 词形。
package secretstore

import (
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sqlcompat"
)

// OpenMariaDB 打开（必要时建表）秘密库 MariaDB 后端。dsn=go-sql-driver DSN，尾段
// database 即 secrets 库（部署侧预建；可用 sqlcompat.PerDatabase 从 CORE_SYSTEM_DB_DSN
// 派生）。path 诊断词=DSN 去凭据词形（不落明文凭据进 stderr——秘密面脱敏延伸到装配锚）。
func OpenMariaDB(dsn string) (*Store, error) {
	db, err := sqlcompat.Open(sqlcompat.MariaDB, dsn)
	if err != nil {
		return nil, fmt.Errorf("secretstore: 打开 (mariadb): %w", err)
	}
	db.SetMaxOpenConns(1) // 单写者
	s := &Store{db: db, path: sanitizeDSN(dsn), backend: sqlcompat.MariaDB}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// migrateMariaDB 幂等建表（MariaDB 词形——与 sqlite migrate 同表同列集）。
func (s *Store) migrateMariaDB() error {
	const ddl = `
CREATE TABLE IF NOT EXISTS secret (
	name       VARCHAR(255) NOT NULL PRIMARY KEY,
	value      MEDIUMTEXT NOT NULL,
	updated_at VARCHAR(64) NOT NULL
);`
	if _, err := s.db.Exec(ddl); err != nil {
		return fmt.Errorf("secretstore: 建表(mariadb): %w", err)
	}
	return nil
}

// sanitizeDSN DSN 脱敏词形（user:pass@tcp(host)/db → user:***@tcp(host)/db——诊断面
// 不携明文凭据）。
func sanitizeDSN(dsn string) string {
	i := strings.Index(dsn, ":")
	j := strings.Index(dsn, "@")
	if i < 0 || j <= i {
		return dsn
	}
	return dsn[:i+1] + "***" + dsn[j:]
}
