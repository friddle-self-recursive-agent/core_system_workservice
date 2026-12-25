// sqlite.go —— 运行态投影存储 SQLite WAL 实现（R-ENG 任务书 §1 sqlite 件）。
// 同仓口径（opslog.OpenSQLite 对齐）：WAL 日志 + busy_timeout 忙等待兜底；连接池=1
// （Core 单写者，concepts/core.md §7；内存库多连接会各自建库）；表前缀 rt_（runtime 投影
// 面，与 ops 账本表 event_log/apply_log 分域）；幂等建表迁移=R-ENG-2（CREATE TABLE IF
// NOT EXISTS，可重建可无损打开既有库）。
// 追加幂等：五类流水行=INSERT OR IGNORE（同 (kind,id) 重放 noop——事件可重语义的存储侧
// 投影）；会话=INSERT OR REPLACE（演化态 upsert，恢复取最新形态）。
package runtimestore

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sqlcompat"

	_ "modernc.org/sqlite" // DriverName=sqlite（opslog 同款驱动）
)

// DriverName sqlite 驱动名（诊断与测试可复用）。
const DriverName = "sqlite"

// SQLiteStore 运行态投影存储（单写者连接池）。issue #268：mariadb 后端同型同语义
// （ops 库内 rt_* 表族 ↔ database ops 的 rt_*）——DML 经 sqlcompat 方言层翻译
// （INSERT IGNORE/REPLACE INTO/rowid→id），DDL 双形态（mariadb.go）。
type SQLiteStore struct {
	db      *sqlcompat.DB
	backend sqlcompat.Backend
}

// openSQLite 打开（必要时建表）runtime store。path 为空 → 进程内存库；文件路径父目录
// 自动创建（opslog 同款口径）。
func openSQLite(path string) (Store, error) {
	if path == "" {
		path = ":memory:"
	} else {
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
		if dir := filepath.Dir(path); dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("runtimestore: 建 DB 目录 %s: %w", dir, err)
			}
		}
	}
	dsn := path
	if path != ":memory:" {
		// WAL（ops-log.md §5 同款）+ 忙等待兜底（外部诊断并发读不阻塞写入方）。
		dsn = "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	}
	db, err := sqlcompat.Open(sqlcompat.SQLite, dsn)
	if err != nil {
		return nil, fmt.Errorf("runtimestore: 打开 %s: %w", path, err)
	}
	db.SetMaxOpenConns(1) // Core 单写者（concepts/core.md §7）；内存库多连接会各自建库
	s := &SQLiteStore{db: db, backend: sqlcompat.SQLite}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// migrate 幂等建表（R-ENG-2——IF NOT EXISTS 可重入；既有库无损打开，六表六前缀 rt_）。
func (s *SQLiteStore) migrate() error {
	if s.backend == sqlcompat.MariaDB {
		return s.migrateMariaDB()
	}
	const ddl = `
CREATE TABLE IF NOT EXISTS rt_trigger_records (
	seq           INTEGER PRIMARY KEY,
	event_id      TEXT NOT NULL DEFAULT '',
	type          TEXT NOT NULL DEFAULT '',
	dedup_key     TEXT NOT NULL DEFAULT '',
	source        TEXT NOT NULL DEFAULT '',
	involved      TEXT NOT NULL DEFAULT '',
	level         TEXT NOT NULL DEFAULT '',
	at            TEXT NOT NULL DEFAULT '',
	received_at   TEXT NOT NULL DEFAULT '',
	route         TEXT NOT NULL DEFAULT '',
	cc            TEXT NOT NULL DEFAULT '',
	for_pred      TEXT NOT NULL DEFAULT '',
	owner         TEXT NOT NULL DEFAULT '',
	exec_json     TEXT NOT NULL DEFAULT '',
	cc_exec_json  TEXT NOT NULL DEFAULT '',
	scope         TEXT NOT NULL DEFAULT '',
	note          TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS rt_run_records (
	run              INTEGER PRIMARY KEY,
	workflow         TEXT NOT NULL DEFAULT '',
	spec_source      TEXT NOT NULL DEFAULT '',
	phases_json      TEXT NOT NULL DEFAULT '[]',
	transitions_json TEXT NOT NULL DEFAULT '[]',
	phase            TEXT NOT NULL DEFAULT '',
	status           TEXT NOT NULL DEFAULT '',
	brakes_json      TEXT NOT NULL DEFAULT '{}',
	history_json     TEXT NOT NULL DEFAULT '[]',
	title            TEXT NOT NULL DEFAULT '',
	trigger_seq      INTEGER NOT NULL DEFAULT 0,
	event_id         TEXT NOT NULL DEFAULT '',
	type             TEXT NOT NULL DEFAULT '',
	dedup_key        TEXT NOT NULL DEFAULT '',
	route            TEXT NOT NULL DEFAULT '',
	owner            TEXT NOT NULL DEFAULT '',
	target           TEXT NOT NULL DEFAULT '',
	involved         TEXT NOT NULL DEFAULT '',
	started_at       TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS rt_workflow_display (
    scope VARCHAR(191) NOT NULL, name VARCHAR(191) NOT NULL,
    title TEXT NOT NULL, description TEXT NOT NULL, revision BIGINT NOT NULL,
    PRIMARY KEY (scope, name)
);
CREATE TABLE IF NOT EXISTS rt_removed_runs (
	run INTEGER PRIMARY KEY
);
CREATE INDEX IF NOT EXISTS rt_run_records_involved ON rt_run_records(involved, run);
CREATE INDEX IF NOT EXISTS rt_run_records_started_at ON rt_run_records(started_at);
CREATE TABLE IF NOT EXISTS rt_delivery_records (
	delivery     INTEGER PRIMARY KEY,
	channel      TEXT NOT NULL DEFAULT '',
	origin       TEXT NOT NULL DEFAULT '',
	status       TEXT NOT NULL DEFAULT '',
	trigger_seq  INTEGER NOT NULL DEFAULT 0,
	event_id     TEXT NOT NULL DEFAULT '',
	type         TEXT NOT NULL DEFAULT '',
	dedup_key    TEXT NOT NULL DEFAULT '',
	level        TEXT NOT NULL DEFAULT '',
	route        TEXT NOT NULL DEFAULT '',
	owner        TEXT NOT NULL DEFAULT '',
	target       TEXT NOT NULL DEFAULT '',
	at           TEXT NOT NULL DEFAULT '',
	attempts     INTEGER NOT NULL DEFAULT 0,
	completed_at TEXT NOT NULL DEFAULT '',
	error        TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS rt_wake_records (
	wake        INTEGER PRIMARY KEY,
	agent       TEXT NOT NULL DEFAULT '',
	origin      TEXT NOT NULL DEFAULT '',
	status      TEXT NOT NULL DEFAULT '',
	level       TEXT NOT NULL DEFAULT '',
	trigger_seq INTEGER NOT NULL DEFAULT 0,
	event_id    TEXT NOT NULL DEFAULT '',
	type        TEXT NOT NULL DEFAULT '',
	dedup_key   TEXT NOT NULL DEFAULT '',
	route       TEXT NOT NULL DEFAULT '',
	owner       TEXT NOT NULL DEFAULT '',
	at          TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS rt_dispatch_records (
	seq             INTEGER PRIMARY KEY,
	agent           TEXT NOT NULL DEFAULT '',
	status          TEXT NOT NULL DEFAULT '',
	auto_level      TEXT NOT NULL DEFAULT '',
	action          TEXT NOT NULL DEFAULT '',
	kind            TEXT NOT NULL DEFAULT '',
	workflow        TEXT NOT NULL DEFAULT '',
	scope           TEXT NOT NULL DEFAULT '',
	connector       TEXT NOT NULL DEFAULT '',
	proposal        TEXT NOT NULL DEFAULT '',
	title           TEXT NOT NULL DEFAULT '',
	summary         TEXT NOT NULL DEFAULT '',
	acceptance_json TEXT NOT NULL DEFAULT '[]',
	priority        TEXT NOT NULL DEFAULT '',
	proposer        TEXT NOT NULL DEFAULT '',
	rv              INTEGER NOT NULL DEFAULT 0,
	event_id        TEXT NOT NULL DEFAULT '',
	nodes_json      TEXT NOT NULL DEFAULT '[]',
	at              TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS rt_service_spawns (
	seq      INTEGER PRIMARY KEY,
	run      INTEGER NOT NULL DEFAULT 0,
	workflow TEXT NOT NULL DEFAULT '',
	node     TEXT NOT NULL DEFAULT '',
	phase    TEXT NOT NULL DEFAULT '',
	service  TEXT NOT NULL DEFAULT '',
	op       TEXT NOT NULL DEFAULT '',
	agent    TEXT NOT NULL DEFAULT '',
	role     TEXT NOT NULL DEFAULT '',
	context  TEXT NOT NULL DEFAULT '[]',
	status   TEXT NOT NULL DEFAULT '',
	failure_edge TEXT NOT NULL DEFAULT '',
	error    TEXT NOT NULL DEFAULT '',
	session  TEXT NOT NULL DEFAULT '',
	at       TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS rt_agentcli_spawns (
	seq      INTEGER PRIMARY KEY,
	run      INTEGER NOT NULL DEFAULT 0,
	workflow TEXT NOT NULL DEFAULT '',
	node     TEXT NOT NULL DEFAULT '',
	phase    TEXT NOT NULL DEFAULT '',
	provider TEXT NOT NULL DEFAULT '',
	role     TEXT NOT NULL DEFAULT '',
	context  TEXT NOT NULL DEFAULT '[]',
	status   TEXT NOT NULL DEFAULT '',
	failure_edge TEXT NOT NULL DEFAULT '',
	error    TEXT NOT NULL DEFAULT '',
	session  TEXT NOT NULL DEFAULT '',
	login_url TEXT NOT NULL DEFAULT '',
	at       TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS rt_intake_sessions (
	session_id      TEXT PRIMARY KEY,
	kind            TEXT NOT NULL DEFAULT '',
	scope           TEXT NOT NULL DEFAULT '',
	name            TEXT NOT NULL DEFAULT '',
	proposer        TEXT NOT NULL DEFAULT '',
	turns           INTEGER NOT NULL DEFAULT 0,
	gen_version     INTEGER NOT NULL DEFAULT 0,
	asking_field    TEXT NOT NULL DEFAULT '',
	ready           INTEGER NOT NULL DEFAULT 0,
	last_dry_run_ok INTEGER NOT NULL DEFAULT 0,
	field_error_cnt INTEGER NOT NULL DEFAULT 0,
	reason_ref      TEXT NOT NULL DEFAULT '',
	fields_json     TEXT NOT NULL DEFAULT '{}',
	sources_json    TEXT NOT NULL DEFAULT '{}',
	created_at      TEXT NOT NULL DEFAULT '',
	updated_at      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS rt_intake_sessions_updated ON rt_intake_sessions(updated_at);
CREATE TABLE IF NOT EXISTS rt_blocked_ledger (
	blocked_key TEXT PRIMARY KEY,
	involved    TEXT NOT NULL DEFAULT '',
	wordform    TEXT NOT NULL DEFAULT '',
	last_at     TEXT NOT NULL DEFAULT '',
	count       INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS rt_timer_states (
	timer_key  TEXT PRIMARY KEY,
	last_fire  TEXT NOT NULL DEFAULT '',
	next_due   TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL DEFAULT ''
);
`
	if _, err := s.db.Exec(ddl); err != nil {
		return fmt.Errorf("runtimestore: 建表: %w", err)
	}
	// 既有 DB 无损升列（opslog 同款口径——幂等：duplicate column 容忍；历史行缺省空=未回填/未审，
	// 读侧零值形态诚实投影不回填写面）：
	//   rt_run_records.session_id   —— G-08 loop 会话关联（唤醒桥受理回执回填）；
	//   rt_run_records.verify_json  —— G-09/G-12 Verify 硬 gate 判定投影（卡 Verify 证据随行）；
	//   rt_wake_records.session_id  —— G-08 loop 会话关联（/v1/loop/current 读面）。
	for _, col := range []struct{ table, name, ddl string }{
		{"rt_run_records", "session_id", `ALTER TABLE rt_run_records ADD COLUMN session_id TEXT NOT NULL DEFAULT ''`},
		{"rt_run_records", "verify_json", `ALTER TABLE rt_run_records ADD COLUMN verify_json TEXT NOT NULL DEFAULT ''`},
		{"rt_run_records", "spec_json", `ALTER TABLE rt_run_records ADD COLUMN spec_json TEXT NOT NULL DEFAULT ''`},
		{"rt_run_records", "history_json", `ALTER TABLE rt_run_records ADD COLUMN history_json TEXT NOT NULL DEFAULT '[]'`},
		{"rt_run_records", "title", `ALTER TABLE rt_run_records ADD COLUMN title TEXT NOT NULL DEFAULT ''`},
		{"rt_wake_records", "session_id", `ALTER TABLE rt_wake_records ADD COLUMN session_id TEXT NOT NULL DEFAULT ''`},
		{"rt_service_spawns", "failure_edge", `ALTER TABLE rt_service_spawns ADD COLUMN failure_edge TEXT NOT NULL DEFAULT ''`},
		{"rt_service_spawns", "error", `ALTER TABLE rt_service_spawns ADD COLUMN error TEXT NOT NULL DEFAULT ''`},
		{"rt_trigger_records", "note", `ALTER TABLE rt_trigger_records ADD COLUMN note TEXT NOT NULL DEFAULT ''`},
	} {
		if _, err := s.db.Exec(col.ddl); err != nil &&
			!strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return fmt.Errorf("runtimestore: %s 升列 %s: %w", col.table, col.name, err)
		}
	}
	return nil
}

// Close 关闭底层连接。
func (s *SQLiteStore) Close() error { return s.db.Close() }

// AppendTimerState timer 调度条目状态 upsert（issue #264——同键覆写最近一次 last/next）。
func (s *SQLiteStore) AppendTimerState(r TimerStateRow) error {
	const q = `INSERT OR REPLACE INTO rt_timer_states (timer_key, last_fire, next_due, updated_at)
VALUES (?,?,?,?)`
	if _, err := s.db.Exec(q, r.Key, r.LastFire, r.NextDue, r.UpdatedAt); err != nil {
		return fmt.Errorf("runtimestore: rt_timer_states 追加: %w", err)
	}
	return nil
}

// ListTimerStates timer 调度条目状态集（key 升序——恢复面全量装载）。
func (s *SQLiteStore) ListTimerStates() ([]TimerStateRow, error) {
	rows, err := s.db.Query(`SELECT timer_key, last_fire, next_due, updated_at FROM rt_timer_states ORDER BY timer_key ASC`)
	if err != nil {
		return nil, fmt.Errorf("runtimestore: rt_timer_states 列举: %w", err)
	}
	defer rows.Close()
	out := []TimerStateRow{}
	for rows.Next() {
		var r TimerStateRow
		if err := rows.Scan(&r.Key, &r.LastFire, &r.NextDue, &r.UpdatedAt); err != nil {
			return nil, fmt.Errorf("runtimestore: 读 rt_timer_states 行: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AppendBlocked blocked 原因持久账 upsert（#294-2——同 key 覆写最近时刻+计数）。
func (s *SQLiteStore) AppendBlocked(r BlockedRow) error {
	const q = `INSERT OR REPLACE INTO rt_blocked_ledger (blocked_key, involved, wordform, last_at, count)
VALUES (?,?,?,?,?)`
	if _, err := s.db.Exec(q, r.Key, r.Involved, r.Wordform, r.LastAt, r.Count); err != nil {
		return fmt.Errorf("runtimestore: rt_blocked_ledger 追加: %w", err)
	}
	return nil
}

// ListBlocked blocked 原因持久账全量（key 升序——恢复面装载）。
func (s *SQLiteStore) ListBlocked() ([]BlockedRow, error) {
	rows, err := s.db.Query(`SELECT blocked_key, involved, wordform, last_at, count FROM rt_blocked_ledger ORDER BY blocked_key ASC`)
	if err != nil {
		return nil, fmt.Errorf("runtimestore: rt_blocked_ledger 列举: %w", err)
	}
	defer rows.Close()
	out := []BlockedRow{}
	for rows.Next() {
		var r BlockedRow
		if err := rows.Scan(&r.Key, &r.Involved, &r.Wordform, &r.LastAt, &r.Count); err != nil {
			return nil, fmt.Errorf("runtimestore: 读 rt_blocked_ledger 行: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AppendTrigger 追加触发留痕（INSERT OR IGNORE——同 seq 重放 noop）。
func (s *SQLiteStore) AppendTrigger(r TriggerRow) error {
	const q = `INSERT OR IGNORE INTO rt_trigger_records
(seq, event_id, type, dedup_key, source, involved, level, at, received_at, route, cc, for_pred, owner, exec_json, cc_exec_json, scope, note)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`
	_, err := s.db.Exec(q, r.Seq, r.EventID, r.Type, r.DedupKey, r.Source, r.Involved, r.Level,
		r.At, r.ReceivedAt, r.Route, r.CC, r.ForPred, r.Owner, r.ExecJSON, r.CCExecJSON, r.Scope, r.Note)
	if err != nil {
		return fmt.Errorf("runtimestore: rt_trigger_records 追加: %w", err)
	}
	return nil
}

// AppendRun 追加/更新对账 run（INSERT OR REPLACE——run 是**可演化投影**：受理落环后随
// 推进迁移/审批信号迁移/会话回填/Verify 判定就地翻转相位与状态，写穿透同 run id 覆写最新
// 形态，恢复取终态）。
func (s *SQLiteStore) AppendRun(r RunRow) error {
	const q = `INSERT OR REPLACE INTO rt_run_records
(run, workflow, spec_source, phases_json, transitions_json, phase, status, brakes_json, title, trigger_seq, event_id, type, dedup_key, route, owner, target, involved, started_at, session_id, verify_json, spec_json, history_json)
SELECT ?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?
WHERE NOT EXISTS (SELECT 1 FROM rt_removed_runs WHERE run = ?)`
	_, err := s.db.Exec(q, r.Run, r.Workflow, r.SpecSource, r.PhasesJSON, r.TransitionsJSON,
		r.Phase, r.Status, r.BrakesJSON, r.Title, r.TriggerSeq, r.EventID, r.Type, r.DedupKey,
		r.Route, r.Owner, r.Target, r.Involved, r.StartedAt, r.SessionID, r.VerifyJSON, r.SpecJSON, historyCol(r.HistoryJSON), r.Run)
	if err != nil {
		return fmt.Errorf("runtimestore: rt_run_records 追加: %w", err)
	}
	return nil
}

// AppendDelivery 追加/更新送达投影（INSERT OR REPLACE——送达是**可演化投影**：受理后随
// 出站起跑/终态翻转就地更新 attempts/status/completed_at，写穿透同 delivery id 覆写最新形态）。
func (s *SQLiteStore) AppendDelivery(r DeliveryRow) error {
	const q = `INSERT OR REPLACE INTO rt_delivery_records
(delivery, channel, origin, status, trigger_seq, event_id, type, dedup_key, level, route, owner, target, at, attempts, completed_at, error)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`
	_, err := s.db.Exec(q, r.Delivery, r.Channel, r.Origin, r.Status, r.TriggerSeq, r.EventID,
		r.Type, r.DedupKey, r.Level, r.Route, r.Owner, r.Target, r.At, r.Attempts,
		r.CompletedAt, r.Error)
	if err != nil {
		return fmt.Errorf("runtimestore: rt_delivery_records 追加: %w", err)
	}
	return nil
}

// AppendWake 追加唤醒投影（同 wake 重放 noop；会话锚回填走 upsert 语义——
// session_id 非空的覆写形态经 AppendWakeSession，受理形态仍 IGNORE 幂等）。
func (s *SQLiteStore) AppendWake(r WakeRow) error {
	const q = `INSERT OR IGNORE INTO rt_wake_records
(wake, agent, origin, status, level, trigger_seq, event_id, type, dedup_key, route, owner, at, session_id)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`
	_, err := s.db.Exec(q, r.Wake, r.Agent, r.Origin, r.Status, r.Level, r.TriggerSeq,
		r.EventID, r.Type, r.DedupKey, r.Route, r.Owner, r.At, r.SessionID)
	if err != nil {
		return fmt.Errorf("runtimestore: rt_wake_records 追加: %w", err)
	}
	return nil
}

// AppendWakeSession 回填唤醒会话锚（G-08 loop 会话关联——同 wake 行就地覆写 session_id；
// 受理形态已落、仅补会话锚的演化面。行缺席=幂等 noop（受理未入库时回填无锚可挂））。
func (s *SQLiteStore) AppendWakeSession(wake int64, sessionID string) error {
	const q = `UPDATE rt_wake_records SET session_id = ? WHERE wake = ?`
	if _, err := s.db.Exec(q, sessionID, wake); err != nil {
		return fmt.Errorf("runtimestore: rt_wake_records 回填 session_id: %w", err)
	}
	return nil
}

// AppendServiceSpawn service 启动投影（INSERT OR REPLACE——同 seq upsert 覆写：受理→会话
// 回填→终态可演化投影，2026-11-27 service session 裁决）。
func (s *SQLiteStore) AppendServiceSpawn(r ServiceSpawnRow) error {
	const q = `INSERT OR REPLACE INTO rt_service_spawns
(seq, run, workflow, node, phase, service, op, agent, role, context, status, failure_edge, error, session, at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`
	_, err := s.db.Exec(q, r.Seq, r.Run, r.Workflow, r.Node, r.Phase, r.Service, r.Op,
		r.Agent, r.Role, r.Context, r.Status, r.FailureEdge, r.Error, r.Session, r.At)
	if err != nil {
		return fmt.Errorf("runtimestore: rt_service_spawns 追加: %w", err)
	}
	return nil
}

// AppendAgentCLISpawn checks the original identity before an update. A
// competing insert must fail on the primary key instead of replacing a row.
func (s *SQLiteStore) AppendAgentCLISpawn(r AgentCLISpawnRow) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old AgentCLISpawnRow
	err = tx.QueryRow("SELECT run, workflow, node, phase, at, session, status FROM rt_agentcli_spawns WHERE seq = ?", r.Seq).
		Scan(&old.Run, &old.Workflow, &old.Node, &old.Phase, &old.At, &old.Session, &old.Status)
	switch err {
	case sql.ErrNoRows:
		const insert = "INSERT INTO rt_agentcli_spawns (seq,run,workflow,node,phase,provider,role,context,status,failure_edge,error,session,login_url,at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)"
		_, err = tx.Exec(insert, r.Seq, r.Run, r.Workflow, r.Node, r.Phase, r.Provider, r.Role, r.Context, r.Status, r.FailureEdge, r.Error, r.Session, r.LoginURL, r.At)
	case nil:
		if !old.accepts(r) {
			return ErrAgentCLISpawnConflict
		}
		_, err = tx.Exec("UPDATE rt_agentcli_spawns SET status=?, failure_edge=?, error=?, session=?, login_url=? WHERE seq=?", r.Status, r.FailureEdge, r.Error, r.Session, r.LoginURL, r.Seq)
	}
	if err != nil {
		return fmt.Errorf("runtimestore: rt_agentcli_spawns 追加: %w", err)
	}
	return tx.Commit()
}

// ListAgentCLISpawns agent-cli 启动行集（seq 升序；since=游标；恢复面——issue #324）。
func (s *SQLiteStore) ListAgentCLISpawns(limit int, since int64) ([]AgentCLISpawnRow, error) {
	rows, err := s.db.Query(`SELECT seq, run, workflow, node, phase, provider, role, context, status, failure_edge, error, session, login_url, at FROM rt_agentcli_spawns WHERE seq > ? ORDER BY seq ASC LIMIT ?`, since, listLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("runtimestore: rt_agentcli_spawns 列举: %w", err)
	}
	defer rows.Close()
	out := []AgentCLISpawnRow{}
	for rows.Next() {
		var r AgentCLISpawnRow
		if err := rows.Scan(&r.Seq, &r.Run, &r.Workflow, &r.Node, &r.Phase, &r.Provider,
			&r.Role, &r.Context, &r.Status, &r.FailureEdge, &r.Error, &r.Session, &r.LoginURL, &r.At); err != nil {
			return nil, fmt.Errorf("runtimestore: 读 rt_agentcli_spawns 行: %w", err)
		}
		r.Cursor = r.Seq
		out = append(out, r)
	}
	return out, rows.Err()
}

// AppendDispatch 追加派单投影（INSERT OR IGNORE——同 seq 重放 noop）。
func (s *SQLiteStore) AppendDispatch(r DispatchRow) error {
	const q = `INSERT OR IGNORE INTO rt_dispatch_records
(seq, agent, status, auto_level, action, kind, workflow, scope, connector, proposal, title, summary, acceptance_json, priority, proposer, rv, event_id, nodes_json, at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`
	_, err := s.db.Exec(q, r.Seq, r.Agent, r.Status, r.AutoLevel, r.Action, r.Kind,
		r.Workflow, r.Scope, r.Connector, r.Proposal, r.Title, r.Summary, r.AcceptanceJSON,
		r.Priority, r.Proposer, r.RV, r.EventID, r.NodesJSON, r.At)
	if err != nil {
		return fmt.Errorf("runtimestore: rt_dispatch_records 追加: %w", err)
	}
	return nil
}

// AppendIntakeSession 追加/更新录入会话（INSERT OR REPLACE——演化态 upsert，同 id 覆写
// 最新投影；恢复取最新形态）。
func (s *SQLiteStore) AppendIntakeSession(r IntakeSessionRow) error {
	const q = `INSERT OR REPLACE INTO rt_intake_sessions
(session_id, kind, scope, name, proposer, turns, gen_version, asking_field, ready, last_dry_run_ok, field_error_cnt, reason_ref, fields_json, sources_json, created_at, updated_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`
	_, err := s.db.Exec(q, r.SessionID, r.Kind, r.Scope, r.Name, r.Proposer, r.Turns,
		r.GenVersion, r.AskingField, boolInt(r.Ready), boolInt(r.LastDryRunOk),
		r.FieldErrorCnt, r.ReasonRef, r.FieldsJSON, r.SourcesJSON, r.CreatedAt, r.UpdatedAt)
	if err != nil {
		return fmt.Errorf("runtimestore: rt_intake_sessions 追加: %w", err)
	}
	return nil
}

// ListTriggers 触发留痕行集（seq 升序；since=游标）。
func (s *SQLiteStore) ListTriggers(limit int, since int64) ([]TriggerRow, error) {
	rows, err := s.db.Query(`SELECT seq, event_id, type, dedup_key, source, involved, level, at, received_at, route, cc, for_pred, owner, exec_json, cc_exec_json, scope, note FROM rt_trigger_records WHERE seq > ? ORDER BY seq ASC LIMIT ?`, since, listLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("runtimestore: rt_trigger_records 列举: %w", err)
	}
	defer rows.Close()
	out := []TriggerRow{}
	for rows.Next() {
		var r TriggerRow
		if err := rows.Scan(&r.Seq, &r.EventID, &r.Type, &r.DedupKey, &r.Source, &r.Involved,
			&r.Level, &r.At, &r.ReceivedAt, &r.Route, &r.CC, &r.ForPred, &r.Owner,
			&r.ExecJSON, &r.CCExecJSON, &r.Scope, &r.Note); err != nil {
			return nil, fmt.Errorf("runtimestore: 读 rt_trigger_records 行: %w", err)
		}
		r.Cursor = r.Seq
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListRuns run 行集（run 升序；since=游标）。
func (s *SQLiteStore) ListRuns(limit int, since int64) ([]RunRow, error) {
	return s.ListRunsQuery(RunQuery{Since: since, Limit: limit})
}

// ListRunsQuery #313 下推查询：workflow 维过滤 + 瘦投影（slim=不读 history_json 列——
// 重载荷按需走单 run trace 面，列表只回词面字段）。语义同 ListRuns（run 升序、游标、
// limit 缺省形态）；q.Workflow 空=不过滤（全量口径零翻转）。mariadb 后端经 sqlcompat
// 方言层同型翻译（列名/占位符形态不变）。
func (s *SQLiteStore) ListRunsQuery(q RunQuery) ([]RunRow, error) {
	histCol := `history_json`
	if q.Slim {
		histCol = `''` // 瘦投影：轨迹列不读（扫表带宽大头；'[]' 语义由载荷层形态兜底）
	}
	definition, brakes, verify := "phases_json, transitions_json", "brakes_json", "verify_json"
	if q.MetricsOnly {
		definition, brakes, verify = "'', ''", "''", "''"
	}
	specCol := "spec_json"
	if q.WorkIndex {
		definition, brakes = "'', ''", "''"
		// spec_json is a map of strings. Avoid transferring model prompts and
		// replay payloads for every historical row. MariaDB uses JSON_UNQUOTE.
		keys := []string{"workflowScope", "nodeArtifacts", "titleSource", "description"}
		if q.Slim {
			keys = append(keys, "delivery", "relations")
		} else {
			verify = "''"
			keys = append(keys, "suspendWhy", "parentRun", "replayOf", "runRequest", "delivery", "planInputs", "worker", "subRuns", "fanoutPlan", "interventions", "rawSessions")
		}
		fields := make([]string, 0, len(keys))
		for _, key := range keys {
			expr := "json_extract(spec_json,'$." + key + "')"
			if s.backend == sqlcompat.MariaDB {
				expr = "json_unquote(" + expr + ")"
			}
			fields = append(fields, "'"+key+"',"+expr)
		}
		specCol = "CASE WHEN json_valid(spec_json) THEN json_object(" + strings.Join(fields, ",") + ") ELSE '{}' END"
	}
	sel := fmt.Sprintf(`SELECT run, workflow, spec_source, %s, phase, status, %s, title, trigger_seq, event_id, type, dedup_key, route, owner, target, involved, started_at, session_id, %s, %s, `, definition, brakes, verify, specCol) + histCol
	from := ` FROM rt_run_records WHERE run > ?`
	order := ` ORDER BY run ASC LIMIT ?`
	args := []any{q.Since}
	if q.Before > 0 { // 反向页：run < before 降序（#313「加载更早」真分页）
		from = ` FROM rt_run_records WHERE run < ?`
		args = []any{q.Before}
		order = ` ORDER BY run DESC LIMIT ?`
	}
	if q.Workflow != "" {
		from += ` AND workflow = ?`
		args = append(args, q.Workflow)
	}
	if !q.StartedFrom.IsZero() {
		from += ` AND (started_at >= ? OR started_at = '')`
		args = append(args, q.StartedFrom.UTC().Format(runQuerySecond))
	}
	if !q.StartedTo.IsZero() {
		from += ` AND started_at < ?`
		args = append(args, q.StartedTo.UTC().Add(time.Second).Format(runQuerySecond))
	}
	if q.SkipFrom > 0 && q.SkipThrough >= q.SkipFrom {
		from += " AND run NOT BETWEEN ? AND ?"
		args = append(args, q.SkipFrom, q.SkipThrough)
	}
	if q.Involved != "" {
		from += ` AND involved = ?`
		args = append(args, q.Involved)
	}
	if q.Run > 0 { // #338 按号下推（详情按号现读不再全库窗口前端自滤）
		from += ` AND run = ?`
		args = append(args, q.Run)
	}
	if q.Status != "" { // #338 状态维下推
		from += ` AND status = ?`
		args = append(args, q.Status)
	}
	if qq := strings.TrimSpace(q.Q); qq != "" { // #393 搜索词下推：全数字=run 号 OR 形态（29768 直接命中）；
		// 否则对 workflow/title/involved/event_id/dedup_key 做包含匹配（daily-page-audit 按
		// workflow 名命中——窗口外 run 不再因前端只拉 100 条而「搜索恒 0 条」）。
		like := "%" + likeEscape(qq) + "%"
		from += ` AND (`
		if n, err := strconv.ParseInt(qq, 10, 64); err == nil && n > 0 {
			from += `run = ? OR `
			args = append(args, n)
		}
		from += `workflow LIKE ? ESCAPE '!' OR title LIKE ? ESCAPE '!' OR involved LIKE ? ESCAPE '!' OR event_id LIKE ? ESCAPE '!' OR dedup_key LIKE ? ESCAPE '!')`
		for i := 0; i < 5; i++ {
			args = append(args, like)
		}
	}
	from += order
	args = append(args, listLimit(q.Limit))
	rows, err := s.db.Query(sel+from, args...)
	if err != nil {
		return nil, fmt.Errorf("runtimestore: rt_run_records 列举: %w", err)
	}
	defer rows.Close()
	out := []RunRow{}
	for rows.Next() {
		var r RunRow
		if err := rows.Scan(&r.Run, &r.Workflow, &r.SpecSource, &r.PhasesJSON, &r.TransitionsJSON,
			&r.Phase, &r.Status, &r.BrakesJSON, &r.Title, &r.TriggerSeq, &r.EventID, &r.Type,
			&r.DedupKey, &r.Route, &r.Owner, &r.Target, &r.Involved, &r.StartedAt,
			&r.SessionID, &r.VerifyJSON, &r.SpecJSON, &r.HistoryJSON); err != nil {
			return nil, fmt.Errorf("runtimestore: 读 rt_run_records 行: %w", err)
		}
		r.Cursor = r.Run
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListDeliveries 送达行集（delivery 升序；since=游标）。
func (s *SQLiteStore) ListDeliveries(limit int, since int64) ([]DeliveryRow, error) {
	rows, err := s.db.Query(`SELECT delivery, channel, origin, status, trigger_seq, event_id, type, dedup_key, level, route, owner, target, at, attempts, completed_at, error FROM rt_delivery_records WHERE delivery > ? ORDER BY delivery ASC LIMIT ?`, since, listLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("runtimestore: rt_delivery_records 列举: %w", err)
	}
	defer rows.Close()
	out := []DeliveryRow{}
	for rows.Next() {
		var r DeliveryRow
		if err := rows.Scan(&r.Delivery, &r.Channel, &r.Origin, &r.Status, &r.TriggerSeq,
			&r.EventID, &r.Type, &r.DedupKey, &r.Level, &r.Route, &r.Owner, &r.Target,
			&r.At, &r.Attempts, &r.CompletedAt, &r.Error); err != nil {
			return nil, fmt.Errorf("runtimestore: 读 rt_delivery_records 行: %w", err)
		}
		r.Cursor = r.Delivery
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListWakes 唤醒行集（wake 升序；since=游标）。
func (s *SQLiteStore) ListWakes(limit int, since int64) ([]WakeRow, error) {
	rows, err := s.db.Query(`SELECT wake, agent, origin, status, level, trigger_seq, event_id, type, dedup_key, route, owner, at, session_id FROM rt_wake_records WHERE wake > ? ORDER BY wake ASC LIMIT ?`, since, listLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("runtimestore: rt_wake_records 列举: %w", err)
	}
	defer rows.Close()
	out := []WakeRow{}
	for rows.Next() {
		var r WakeRow
		if err := rows.Scan(&r.Wake, &r.Agent, &r.Origin, &r.Status, &r.Level, &r.TriggerSeq,
			&r.EventID, &r.Type, &r.DedupKey, &r.Route, &r.Owner, &r.At, &r.SessionID); err != nil {
			return nil, fmt.Errorf("runtimestore: 读 rt_wake_records 行: %w", err)
		}
		r.Cursor = r.Wake
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListServiceSpawns service 启动行集（seq 升序；since=游标；2026-11-27 恢复面）。
func (s *SQLiteStore) ListServiceSpawns(limit int, since int64) ([]ServiceSpawnRow, error) {
	rows, err := s.db.Query(`SELECT seq, run, workflow, node, phase, service, op, agent, role, context, status, failure_edge, error, session, at FROM rt_service_spawns WHERE seq > ? ORDER BY seq ASC LIMIT ?`, since, listLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("runtimestore: rt_service_spawns 列举: %w", err)
	}
	defer rows.Close()
	out := []ServiceSpawnRow{}
	for rows.Next() {
		var r ServiceSpawnRow
		if err := rows.Scan(&r.Seq, &r.Run, &r.Workflow, &r.Node, &r.Phase, &r.Service, &r.Op,
			&r.Agent, &r.Role, &r.Context, &r.Status, &r.FailureEdge, &r.Error, &r.Session, &r.At); err != nil {
			return nil, fmt.Errorf("runtimestore: 读 rt_service_spawns 行: %w", err)
		}
		r.Cursor = r.Seq
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListDispatches 派单行集（seq 升序；since=游标）。
func (s *SQLiteStore) ListDispatches(limit int, since int64) ([]DispatchRow, error) {
	rows, err := s.db.Query(`SELECT seq, agent, status, auto_level, action, kind, workflow, scope, connector, proposal, title, summary, acceptance_json, priority, proposer, rv, event_id, nodes_json, at FROM rt_dispatch_records WHERE seq > ? ORDER BY seq ASC LIMIT ?`, since, listLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("runtimestore: rt_dispatch_records 列举: %w", err)
	}
	defer rows.Close()
	out := []DispatchRow{}
	for rows.Next() {
		var r DispatchRow
		if err := rows.Scan(&r.Seq, &r.Agent, &r.Status, &r.AutoLevel, &r.Action, &r.Kind,
			&r.Workflow, &r.Scope, &r.Connector, &r.Proposal, &r.Title, &r.Summary,
			&r.AcceptanceJSON, &r.Priority, &r.Proposer, &r.RV, &r.EventID, &r.NodesJSON, &r.At); err != nil {
			return nil, fmt.Errorf("runtimestore: 读 rt_dispatch_records 行: %w", err)
		}
		r.Cursor = r.Seq
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListIntakeSessions 会话行集（rowid 升序游标——行序不透明，消费方透传；updated_at 索引
// 供诊断）。upsert 同 id 覆写后 rowid 不变（REPLACE 语义=删旧插新，rowid 重排——游标
// 分页以本轮 List 内单调为准，恢复面用全量拉取不依赖跨轮 rowid 稳定性）。
func (s *SQLiteStore) ListIntakeSessions(limit int, since int64) ([]IntakeSessionRow, error) {
	rows, err := s.db.Query(`SELECT rowid, session_id, kind, scope, name, proposer, turns, gen_version, asking_field, ready, last_dry_run_ok, field_error_cnt, reason_ref, fields_json, sources_json, created_at, updated_at FROM rt_intake_sessions WHERE rowid > ? ORDER BY rowid ASC LIMIT ?`, since, listLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("runtimestore: rt_intake_sessions 列举: %w", err)
	}
	defer rows.Close()
	out := []IntakeSessionRow{}
	for rows.Next() {
		var r IntakeSessionRow
		var ready, dryOk int
		if err := rows.Scan(&r.Cursor, &r.SessionID, &r.Kind, &r.Scope, &r.Name, &r.Proposer,
			&r.Turns, &r.GenVersion, &r.AskingField, &ready, &dryOk, &r.FieldErrorCnt,
			&r.ReasonRef, &r.FieldsJSON, &r.SourcesJSON, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, fmt.Errorf("runtimestore: 读 rt_intake_sessions 行: %w", err)
		}
		r.Ready, r.LastDryRunOk = ready == 1, dryOk == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

// boolInt 布尔 → SQLite 整形（0/1）。
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// historyCol 运行轨迹列兜底（F-04——空列归 '[]' 字面形态：null=缺席语义、[]=声明为空，
// 消费方可 len，与 run 相位载荷形状归一口径一致）。
func historyCol(s string) string {
	if s == "" {
		return "[]"
	}
	return s
}

// DeleteWorkflowHistory 真删某 workflow 的历史投影（run/service-spawn/dispatch 三表）。
// 2026-12-02 用户令「真删」：只清运行时投影，不动 event_log/apply_log 账本。
func (s *SQLiteStore) DeleteWorkflowHistory(workflow string) (HistoryPurge, error) {
	var out HistoryPurge
	if s == nil || s.db == nil || workflow == "" {
		return out, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var blocked int
	if err := tx.QueryRow("SELECT COUNT(*) FROM rt_run_records WHERE workflow = ? AND (status IS NULL OR status NOT IN ("+TerminalStatusSQLList()+"))", workflow).Scan(&blocked); err != nil {
		return out, err
	}
	if blocked > 0 {
		return out, ErrHistoryInFlight
	}
	if _, err := tx.Exec("INSERT OR IGNORE INTO rt_removed_runs (run) SELECT run FROM rt_run_records WHERE workflow = ?", workflow); err != nil {
		return out, err
	}
	for _, q := range []struct {
		sql string
		dst *int
	}{
		{"DELETE FROM rt_run_records WHERE workflow = ?", &out.Runs},
		{"DELETE FROM rt_service_spawns WHERE workflow = ?", &out.Spawns},
		{"DELETE FROM rt_agentcli_spawns WHERE workflow = ?", &out.Spawns},
		{"DELETE FROM rt_dispatch_records WHERE workflow = ?", &out.Dispatches},
	} {
		res, err := tx.Exec(q.sql, workflow)
		if err != nil {
			return HistoryPurge{}, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return HistoryPurge{}, err
		}
		*q.dst += int(n)
	}
	if err := tx.Commit(); err != nil {
		return HistoryPurge{}, err
	}
	return out, nil
}

// DeleteRun 真删单条 run 的投影行（rt_run_records + 该 run 的 rt_service_spawns）。
// 2026-12-02 用户令「运行时也可以删除」：单条删，不动同名其余 run；账本不动。
func (s *SQLiteStore) DeleteRun(run int64) (HistoryPurge, error) {
	var out HistoryPurge
	if s == nil || s.db == nil || run <= 0 {
		return out, nil
	}
	for _, q := range []struct {
		sql string
		dst *int
	}{
		{"DELETE FROM rt_run_records WHERE run = ?", &out.Runs},
		{"DELETE FROM rt_service_spawns WHERE run = ?", &out.Spawns},
		{"DELETE FROM rt_agentcli_spawns WHERE run = ?", &out.Spawns},
	} {
		res, err := s.db.Exec(q.sql, run)
		if err != nil {
			return out, err
		}
		if n, err := res.RowsAffected(); err == nil {
			*q.dst = int(n)
		}
	}
	return out, nil
}

// PurgeTerminalRuns 删除终态且 started_at 早于 cutoff 的 run 行（opt-44 归档）。
func (s *SQLiteStore) PurgeTerminalRuns(cutoff time.Time) (int, error) {
	cut := cutoff.UTC().Format(time.RFC3339Nano)
	res, err := s.db.Exec(`DELETE FROM rt_run_records WHERE status IN (`+TerminalStatusSQLList()+`) AND started_at < ?`, cut)
	if err != nil {
		return 0, fmt.Errorf("runtimestore: 归档终态 run: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
