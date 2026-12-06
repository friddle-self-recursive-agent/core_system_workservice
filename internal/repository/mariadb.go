// mariadb.go —— 文档库 MariaDB 后端（issue #268：--docs-backend mariadb；docs.db ↔
// database docs 一一对应）。同接口同语义：resourceVersion 乐观锁（显式事务=InnoDB 行锁/
// 事务承担 sqlite 立即事务的读改写原子职责）、串行写队列（Go 侧单 goroutine，与存储
// 引擎无关）、doc_history 逐次账、SeedFromLayout 空库种子导入、doc_cleanup（R-DOC-11）、
// Watch 进程内扇出——全部经 SQLiteRepo 同一实现，差异只在：
//   - 连接：go-sql-driver/mysql（sqlcompat.Open 追加 multiStatements/utf8mb4）；
//   - DDL：显式 MariaDB 词形（TEXT 无 DEFAULT → 短列 VARCHAR；AUTOINCREMENT →
//     AUTO_INCREMENT；CREATE INDEX IF NOT EXISTS MariaDB 10.1+ 原生支持）；
//   - 升列幂等判据：MariaDB duplicate column 报错词形 `Duplicate column name`（大小写
//     不敏感匹配与 sqlite 同口径）；
//   - DML 词形：sqlcompat 方言层翻译（upsert/INSERT IGNORE/FROM DUAL/LENGTH 等）。
//
// database 选择：DSN 尾段即 database（部署侧预建 docs/ops/secrets 三库+cored 账号——
// issue 对应关系段；缺库=驱动连接错误可见不静默，本层不代建 database）。
package repository

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sqlcompat"
)

// MariaDBReadPool MariaDB 后端读连接池上限（G-15 读侧并行同口径——InnoDB MVCC 读者
// 不阻塞写者；写面仍串行队列单写者）。
const MariaDBReadPool = 4

// OpenMariaDB 打开（必要时建表）文档库 MariaDB 后端。dsn=go-sql-driver DSN，尾段
// database 即 docs 库（部署侧预建；可用 sqlcompat.PerDatabase 从 CORE_SYSTEM_DB_DSN
// 派生）。seedRoot 非空且库为空 → 一次性种子导入（与 sqlite 后端同路径同幂等口径）。
func OpenMariaDB(dsn string, sch *scheme.Scheme, opts *Options, seedRoot string) (*SQLiteRepo, error) {
	if sch == nil {
		return nil, errors.New("repository: 需 scheme 注册表（野对象闸门）")
	}
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("repository: mariadb 后端需 DSN（--docs-db 或 CORE_SYSTEM_DB_DSN，尾段=database docs）")
	}
	db, err := sqlcompat.Open(sqlcompat.MariaDB, dsn)
	if err != nil {
		return nil, fmt.Errorf("repository: 打开 docs DB (mariadb): %w", err)
	}
	r := &SQLiteRepo{
		db:      db,
		backend: sqlcompat.MariaDB,
		sch:     sch,
		reqs:    make(chan *writeReq),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
		subs:    map[chan string]struct{}{},
	}
	db.SetMaxOpenConns(MariaDBReadPool)
	db.SetMaxIdleConns(MariaDBReadPool)
	r.maxConns = MariaDBReadPool
	if opts != nil {
		r.opts = *opts
	}
	if err := r.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if seedRoot != "" {
		n, err := r.SeedFromLayout(seedRoot)
		if err != nil {
			_ = db.Close()
			return nil, err
		}
		if n > 0 {
			fmt.Fprintf(os.Stderr, "repository: docs DB(mariadb) 种子导入 %d 对象（来自 %s；非空库不导入=幂等）\n", n, seedRoot)
		}
	}
	go r.processWrites()
	return r, nil
}

// migrateMariaDB 幂等建表（MariaDB 词形——与 sqlite migrate 同一表族同列集）：
//   - TEXT 列不得带 DEFAULT → 短列 VARCHAR(1024)（键列 255——复合主键 InnoDB 索引长度
//     3072B 限额内）、正文 MEDIUMTEXT；
//   - INTEGER PRIMARY KEY AUTOINCREMENT → INT NOT NULL AUTO_INCREMENT PRIMARY KEY；
//   - CREATE INDEX IF NOT EXISTS：MariaDB 10.1+ 原生（幂等建索引同口径）。
func (r *SQLiteRepo) migrateMariaDB() error {
	const ddl = `
CREATE TABLE IF NOT EXISTS doc (
	kind             VARCHAR(255) NOT NULL,
	scope            VARCHAR(255) NOT NULL,
	name             VARCHAR(255) NOT NULL,
	content          MEDIUMTEXT NOT NULL,
	resource_version BIGINT NOT NULL DEFAULT 0,
	updated_at       VARCHAR(64) NOT NULL,
	PRIMARY KEY (kind, scope, name)
);
CREATE INDEX IF NOT EXISTS doc_kind_scope ON doc(kind, scope);
CREATE TABLE IF NOT EXISTS doc_history (
	id            INT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	kind          VARCHAR(255) NOT NULL,
	scope         VARCHAR(255) NOT NULL,
	name          VARCHAR(255) NOT NULL,
	rev           BIGINT NOT NULL,
	content       MEDIUMTEXT NOT NULL,
	applied_at    VARCHAR(64) NOT NULL,
	field_manager VARCHAR(255) NOT NULL
);
CREATE INDEX IF NOT EXISTS doc_history_key ON doc_history(kind, scope, name, rev);`
	if _, err := r.db.Exec(ddl); err != nil {
		return fmt.Errorf("repository: docs DB(mariadb) 建表: %w", err)
	}
	return nil
}

// duplicateColumnErr 存储后端「列已存在」报错判据（升列幂等——sqlite "duplicate column"
// 与 MariaDB "Duplicate column name" 双词形统一收口）。
func duplicateColumnErr(err error) bool {
	if err == nil {
		return false
	}
	e := strings.ToLower(err.Error())
	return strings.Contains(e, "duplicate column")
}
