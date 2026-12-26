// mariadb.go —— ops DB MariaDB 后端（issue #268：ops.db ↔ database ops 一一对应）。
// 同接口同语义：opslog.Store 冻结签名不变、append-only 账表、幂等升列。差异：
//   - 连接：go-sql-driver/mysql（sqlcompat.Open 追加 multiStatements/utf8mb4）；
//   - DDL 显式 MariaDB 形态（TEXT 无 DEFAULT → VARCHAR/MEDIUMTEXT；CREATE INDEX IF
//     NOT EXISTS MariaDB 10.1+ 原生）；
//   - rowid：apply_log/event_log 显式自增 id 列（append-only 插入序=归档序，与 sqlite
//     rowid 语义对齐；DML 里 ORDER BY rowid 经 sqlcompat 翻译为 ORDER BY id）；
//   - 升列：MariaDB 建表 DDL 恒含全列（新部署零升列；既有 mariadb 库升列走 duplicate
//     column 幂等容忍，与 sqlite 同口径）。
package opslog

import (
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sqlcompat"
)

// OpenMariaDB 打开（必要时建表）ops DB MariaDB 后端。dsn=go-sql-driver DSN，尾段
// database 即 ops 库（部署侧预建；可用 sqlcompat.PerDatabase 从 CORE_SYSTEM_DB_DSN 派生）。
func OpenMariaDB(dsn string) (*SQLiteStore, error) {
	db, err := sqlcompat.Open(sqlcompat.MariaDB, dsn)
	if err != nil {
		return nil, fmt.Errorf("opslog: 打开 ops DB (mariadb): %w", err)
	}
	db.SetMaxOpenConns(1) // Core 单写者（concepts/core.md §7 串行队列——InnoDB 行锁兜底跨进程残余并发）
	s := &SQLiteStore{db: db, backend: sqlcompat.MariaDB}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// migrateMariaDB 幂等建表（MariaDB 形态——与 sqlite migrate 同表族同列集 + id 序列列）。
func (s *SQLiteStore) migrateMariaDB() error {
	const ddl = `
CREATE TABLE IF NOT EXISTS apply_log (
	id               BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	ts               VARCHAR(64) NOT NULL,
	field_manager    VARCHAR(255) NOT NULL,
	subject          VARCHAR(255) NOT NULL,
	obj              VARCHAR(255) NOT NULL,
	resource_version BIGINT NOT NULL DEFAULT 0,
	result           VARCHAR(64) NOT NULL,
	policy_decisions MEDIUMTEXT NOT NULL,
	reason_ref       MEDIUMTEXT NOT NULL,
	provenance       MEDIUMTEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS apply_log_obj    ON apply_log(obj);
CREATE INDEX IF NOT EXISTS apply_log_result ON apply_log(result);
CREATE TABLE IF NOT EXISTS event_log (
	id        BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	ts        VARCHAR(64) NOT NULL,
	event_id  VARCHAR(255) NOT NULL,
	type      VARCHAR(255) NOT NULL,
	source    VARCHAR(255) NOT NULL,
	involved  MEDIUMTEXT NOT NULL,
	dedup_key VARCHAR(255) NOT NULL,
	severity  VARCHAR(64) NOT NULL,
	routed_to MEDIUMTEXT NOT NULL,
	scope     VARCHAR(255) NOT NULL,
	run       BIGINT NOT NULL DEFAULT 0,
	note      TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS event_log_type ON event_log(type);
CREATE TABLE IF NOT EXISTS approval_log (
	ts               VARCHAR(64) NOT NULL,
	approval_id      VARCHAR(255) NOT NULL,
	obj              VARCHAR(255) NOT NULL,
	decision         VARCHAR(64) NOT NULL,
	judged_by        VARCHAR(255) NOT NULL,
	field_manager    VARCHAR(255) NOT NULL,
	resource_version BIGINT NOT NULL DEFAULT 0,
	reason_ref       MEDIUMTEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS approval_log_decision ON approval_log(decision);
CREATE INDEX IF NOT EXISTS approval_log_obj      ON approval_log(obj);
CREATE TABLE IF NOT EXISTS draft (
	kind             VARCHAR(255) NOT NULL,
	scope            VARCHAR(255) NOT NULL,
	name             VARCHAR(255) NOT NULL,
	content          MEDIUMTEXT NOT NULL,
	field_manager    VARCHAR(255) NOT NULL,
	reason_ref       MEDIUMTEXT NOT NULL,
	summary          MEDIUMTEXT NOT NULL,
	base_rv          BIGINT NOT NULL DEFAULT 0,
	base_sha VARCHAR(128) NOT NULL DEFAULT '',
	anchor           MEDIUMTEXT NOT NULL,
	superseded_by    VARCHAR(255) NOT NULL,
	superseded_at    VARCHAR(64) NOT NULL,
	supersede_reason MEDIUMTEXT NOT NULL,
	supersede_by     VARCHAR(255) NOT NULL,
	created_at       VARCHAR(64) NOT NULL,
	updated_at       VARCHAR(64) NOT NULL,
	PRIMARY KEY (kind, scope, name)
);
CREATE TABLE IF NOT EXISTS session_heartbeat (
	session_id    VARCHAR(255) NOT NULL,
	ts            VARCHAR(64) NOT NULL,
	phase         VARCHAR(64) NOT NULL,
	last_action   VARCHAR(1024) NOT NULL,
	task_name     VARCHAR(255) NOT NULL,
	long_task     INT NOT NULL DEFAULT 0,
	heal_attempts INT NOT NULL DEFAULT 0,
	healed_at     VARCHAR(64) NOT NULL,
	state         VARCHAR(64) NOT NULL,
	updated_at    VARCHAR(64) NOT NULL,
	PRIMARY KEY (session_id)
);
CREATE INDEX IF NOT EXISTS session_heartbeat_updated ON session_heartbeat(updated_at);
`
	if _, err := s.db.Exec(ddl + loginSessionDDL); err != nil {
		return fmt.Errorf("opslog: 建表(mariadb): %w", err)
	}
	if _, err := s.db.Exec("ALTER TABLE draft ADD COLUMN base_sha VARCHAR(128) NOT NULL DEFAULT ''"); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return fmt.Errorf("opslog: draft base_sha: %w", err)
	}
	// #335 既有 MariaDB 库无损升列：apply_log 补 provenance 列（与 sqlite migrate 同口径幂等）。
	if _, err := s.db.Exec(`ALTER TABLE apply_log ADD COLUMN provenance VARCHAR(1024) NOT NULL DEFAULT ''`); err != nil &&
		!strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return fmt.Errorf("opslog: apply_log 升列 provenance(mariadb): %w", err)
	}
	// Existing MariaDB deployments may carry long audit references that exceed
	// the original VARCHAR(1024) limits. Widen them without dropping data.
	for _, ddl := range []string{
		"ALTER TABLE apply_log MODIFY reason_ref MEDIUMTEXT NOT NULL",
		"ALTER TABLE approval_log MODIFY reason_ref MEDIUMTEXT NOT NULL",
		"ALTER TABLE draft MODIFY reason_ref MEDIUMTEXT NOT NULL",
		"ALTER TABLE draft MODIFY supersede_reason MEDIUMTEXT NOT NULL",
		"ALTER TABLE event_log MODIFY involved MEDIUMTEXT NOT NULL",
		"ALTER TABLE event_log MODIFY routed_to MEDIUMTEXT NOT NULL",
	} {
		if _, err := s.db.Exec(ddl); err != nil {
			return fmt.Errorf("opslog: 扩宽文本列(mariadb): %w", err)
		}
	}
	return nil
}
