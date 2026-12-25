// mariadb.go —— 运行态投影存储 MariaDB 后端（issue #268：ops 库 rt_* 表族 ↔ database
// ops 的 rt_*；--runtime-store mariadb / 驱动注册表 Register("mariadb")）。同接口
// （runtimestore.Store）同语义：追加幂等（INSERT IGNORE）、可演化 upsert（REPLACE INTO）、
// 序号续接、DeleteWorkflowHistory/DeleteRun/PurgeTerminalRuns 全通。差异：
//   - 连接：go-sql-driver/mysql；
//   - DDL 显式 MariaDB 形态；流水表主键=Go 侧序号直投（BIGINT PK，非自增——与 sqlite
//     INTEGER PRIMARY KEY 同语义）；
//   - rowid：rt_intake_sessions 显式自增 id 列（AUTO_INCREMENT 副键——sqlite rowid 的
//     入库序语义对齐；REPLACE 删旧插新 id 重排，与 sqlite REPLACE 语义一致，游标分页
//     口径不变）；
//   - 单写者：连接池=1（Go 侧串行队列同口径；InnoDB 行锁兜底跨进程残余并发）。
package runtimestore

import (
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sqlcompat"
)

// MariaDBDriverName 驱动注册名（registry.Register("mariadb")——与 sqlite|memory 并列，
// Drivers() 诊断面可见）。
const MariaDBDriverName = "mariadb"

func init() {
	Register(MariaDBDriverName, openMariaDB)
}

// openMariaDB Opener 签名入口（dsn=go-sql-driver DSN，尾段 database 即 ops 库；
// 部署侧预建，缺库=驱动连接错误可见不静默）。
func openMariaDB(dsn string) (Store, error) {
	db, err := sqlcompat.Open(sqlcompat.MariaDB, dsn)
	if err != nil {
		return nil, fmt.Errorf("runtimestore: 打开 (mariadb): %w", err)
	}
	db.SetMaxOpenConns(1) // Core 单写者（concepts/core.md §7）
	s := &SQLiteStore{db: db, backend: sqlcompat.MariaDB}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// migrateMariaDB 幂等建表（MariaDB 形态——与 sqlite migrate 同表族同列集）。
func (s *SQLiteStore) migrateMariaDB() error {
	const ddl = `
CREATE TABLE IF NOT EXISTS rt_trigger_records (
	seq           BIGINT NOT NULL PRIMARY KEY,
	event_id      VARCHAR(255) NOT NULL,
	type          VARCHAR(255) NOT NULL,
	dedup_key     VARCHAR(255) NOT NULL,
	source        VARCHAR(255) NOT NULL,
	involved      VARCHAR(1024) NOT NULL,
	level         VARCHAR(64) NOT NULL,
	at            VARCHAR(64) NOT NULL,
	received_at   VARCHAR(64) NOT NULL,
	route         VARCHAR(255) NOT NULL,
	cc            VARCHAR(255) NOT NULL,
	for_pred      MEDIUMTEXT NOT NULL,
	owner         VARCHAR(255) NOT NULL,
	exec_json     MEDIUMTEXT NOT NULL,
	cc_exec_json  MEDIUMTEXT NOT NULL,
	scope         VARCHAR(255) NOT NULL,
	note          MEDIUMTEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS rt_run_records (
	run              BIGINT NOT NULL PRIMARY KEY,
	workflow         VARCHAR(255) NOT NULL,
	spec_source      VARCHAR(255) NOT NULL,
	phases_json      MEDIUMTEXT NOT NULL,
	transitions_json MEDIUMTEXT NOT NULL,
	phase            VARCHAR(64) NOT NULL,
	status           VARCHAR(64) NOT NULL,
	brakes_json      MEDIUMTEXT NOT NULL,
	title            VARCHAR(1024) NOT NULL DEFAULT '',
	history_json     MEDIUMTEXT NOT NULL,
	trigger_seq      BIGINT NOT NULL DEFAULT 0,
	event_id         VARCHAR(255) NOT NULL,
	type             VARCHAR(255) NOT NULL,
	dedup_key        VARCHAR(255) NOT NULL,
	route            VARCHAR(255) NOT NULL,
	owner            VARCHAR(255) NOT NULL,
	target           VARCHAR(255) NOT NULL,
	involved         VARCHAR(1024) NOT NULL,
	started_at       VARCHAR(64) NOT NULL,
	session_id       VARCHAR(255) NOT NULL,
	verify_json      MEDIUMTEXT NOT NULL,
	spec_json        MEDIUMTEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS rt_workflow_display (
    scope VARCHAR(191) NOT NULL, name VARCHAR(191) NOT NULL,
    title TEXT NOT NULL, description TEXT NOT NULL, revision BIGINT NOT NULL,
    PRIMARY KEY (scope, name)
);
CREATE TABLE IF NOT EXISTS rt_run_workspaces (
    run BIGINT NOT NULL, target VARCHAR(64) NOT NULL, handle VARCHAR(24) NOT NULL,
    binding TEXT NOT NULL, PRIMARY KEY(run, target), UNIQUE(handle)
);
CREATE TABLE IF NOT EXISTS rt_removed_runs (
	run BIGINT PRIMARY KEY
);
CREATE INDEX IF NOT EXISTS rt_run_records_involved ON rt_run_records(involved(191), run);
CREATE INDEX IF NOT EXISTS rt_run_records_started_at ON rt_run_records(started_at);
CREATE TABLE IF NOT EXISTS rt_delivery_records (
	delivery     BIGINT NOT NULL PRIMARY KEY,
	channel      VARCHAR(255) NOT NULL,
	origin       VARCHAR(255) NOT NULL,
	status       VARCHAR(64) NOT NULL,
	trigger_seq  BIGINT NOT NULL DEFAULT 0,
	event_id     VARCHAR(255) NOT NULL,
	type         VARCHAR(255) NOT NULL,
	dedup_key    VARCHAR(255) NOT NULL,
	level        VARCHAR(64) NOT NULL,
	route        VARCHAR(255) NOT NULL,
	owner        VARCHAR(255) NOT NULL,
	target       VARCHAR(255) NOT NULL,
	at           VARCHAR(64) NOT NULL,
	attempts     INT NOT NULL DEFAULT 0,
	completed_at VARCHAR(64) NOT NULL,
	error        MEDIUMTEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS rt_wake_records (
	wake        BIGINT NOT NULL PRIMARY KEY,
	agent       VARCHAR(255) NOT NULL,
	origin      VARCHAR(255) NOT NULL,
	status      VARCHAR(64) NOT NULL,
	level       VARCHAR(64) NOT NULL,
	trigger_seq BIGINT NOT NULL DEFAULT 0,
	event_id    VARCHAR(255) NOT NULL,
	type        VARCHAR(255) NOT NULL,
	dedup_key   VARCHAR(255) NOT NULL,
	route       VARCHAR(255) NOT NULL,
	owner       VARCHAR(255) NOT NULL,
	at          VARCHAR(64) NOT NULL,
	session_id  VARCHAR(255) NOT NULL
);
CREATE TABLE IF NOT EXISTS rt_dispatch_records (
	seq             BIGINT NOT NULL PRIMARY KEY,
	agent           VARCHAR(255) NOT NULL,
	status          VARCHAR(64) NOT NULL,
	auto_level      VARCHAR(64) NOT NULL,
	action          VARCHAR(64) NOT NULL,
	kind            VARCHAR(255) NOT NULL,
	workflow        VARCHAR(255) NOT NULL,
	scope           VARCHAR(255) NOT NULL,
	connector       VARCHAR(255) NOT NULL,
	proposal        VARCHAR(255) NOT NULL,
	title           VARCHAR(1024) NOT NULL,
	summary         MEDIUMTEXT NOT NULL,
	acceptance_json MEDIUMTEXT NOT NULL,
	priority        VARCHAR(64) NOT NULL,
	proposer        VARCHAR(255) NOT NULL,
	rv              BIGINT NOT NULL DEFAULT 0,
	event_id        VARCHAR(255) NOT NULL,
	nodes_json      MEDIUMTEXT NOT NULL,
	at              VARCHAR(64) NOT NULL
);
CREATE TABLE IF NOT EXISTS rt_service_spawns (
	seq          BIGINT NOT NULL PRIMARY KEY,
	run          BIGINT NOT NULL DEFAULT 0,
	workflow     VARCHAR(255) NOT NULL,
	node         VARCHAR(255) NOT NULL,
	phase        VARCHAR(64) NOT NULL,
	service      VARCHAR(255) NOT NULL,
	op           VARCHAR(64) NOT NULL,
	agent        VARCHAR(255) NOT NULL,
	role         VARCHAR(255) NOT NULL,
	context      MEDIUMTEXT NOT NULL,
	status       VARCHAR(64) NOT NULL,
	failure_edge VARCHAR(255) NOT NULL,
	error        MEDIUMTEXT NOT NULL,
	session      VARCHAR(255) NOT NULL,
	at           VARCHAR(64) NOT NULL
);
CREATE TABLE IF NOT EXISTS rt_agentcli_spawns (
    seq BIGINT NOT NULL PRIMARY KEY, run BIGINT NOT NULL DEFAULT 0,
    workflow VARCHAR(255) NOT NULL, node VARCHAR(255) NOT NULL, phase VARCHAR(64) NOT NULL,
    provider VARCHAR(255) NOT NULL, role VARCHAR(255) NOT NULL, context MEDIUMTEXT NOT NULL,
    status VARCHAR(64) NOT NULL, failure_edge VARCHAR(255) NOT NULL, error MEDIUMTEXT NOT NULL,
    session VARCHAR(255) NOT NULL, login_url MEDIUMTEXT NOT NULL, at VARCHAR(64) NOT NULL
);
CREATE INDEX IF NOT EXISTS rt_agentcli_spawns_run ON rt_agentcli_spawns(run);
CREATE INDEX IF NOT EXISTS rt_service_spawns_run ON rt_service_spawns(run);
CREATE TABLE IF NOT EXISTS rt_intake_sessions (
	id              BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	session_id      VARCHAR(255) NOT NULL UNIQUE,
	kind            VARCHAR(64) NOT NULL,
	scope           VARCHAR(255) NOT NULL,
	name            VARCHAR(255) NOT NULL,
	proposer        VARCHAR(255) NOT NULL,
	turns           INT NOT NULL DEFAULT 0,
	gen_version     BIGINT NOT NULL DEFAULT 0,
	asking_field    VARCHAR(255) NOT NULL,
	ready           INT NOT NULL DEFAULT 0,
	last_dry_run_ok INT NOT NULL DEFAULT 0,
	field_error_cnt INT NOT NULL DEFAULT 0,
	reason_ref      VARCHAR(1024) NOT NULL,
	fields_json     MEDIUMTEXT NOT NULL,
	sources_json    MEDIUMTEXT NOT NULL,
	created_at      VARCHAR(64) NOT NULL,
	updated_at      VARCHAR(64) NOT NULL
);
CREATE INDEX IF NOT EXISTS rt_intake_sessions_updated ON rt_intake_sessions(updated_at);
CREATE TABLE IF NOT EXISTS rt_blocked_ledger (
	blocked_key VARCHAR(512) NOT NULL PRIMARY KEY,
	involved    VARCHAR(255) NOT NULL,
	wordform    VARCHAR(512) NOT NULL,
	last_at     VARCHAR(64) NOT NULL,
	count       BIGINT NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS rt_timer_states (
	timer_key  VARCHAR(255) NOT NULL PRIMARY KEY,
	last_fire  VARCHAR(64) NOT NULL,
	next_due   VARCHAR(64) NOT NULL,
	updated_at VARCHAR(64) NOT NULL
);
`
	if _, err := s.db.Exec(ddl); err != nil {
		return fmt.Errorf("runtimestore: 建表(mariadb): %w", err)
	}
	// 既有 DB 无损升列（issue #348——与 sqlite migrate 同构、幂等；1060 duplicate column
	// 容忍，历史行 title 缺省空串=未回填，读侧零值诚实投影不回填写面）。
	// 口径：后续每给 sqlite migrate 的升列清单追加一项，须同步在此登记 MariaDB 形态
	// （VARCHAR(1024)≈TEXT 定长安全上界；DEFAULT 与 sqlite 同值）。
	for _, col := range []struct{ table, name, ddl string }{
		{"rt_run_records", "title", `ALTER TABLE rt_run_records ADD COLUMN title VARCHAR(1024) NOT NULL DEFAULT ''`},
	} {
		if _, err := s.db.Exec(col.ddl); err != nil &&
			!strings.Contains(strings.ToLower(err.Error()), "duplicate column") &&
			!strings.Contains(strings.ToLower(err.Error()), "error 1060") {
			return fmt.Errorf("runtimestore: %s 升列 %s (mariadb): %w", col.table, col.name, err)
		}
	}
	return nil
}
