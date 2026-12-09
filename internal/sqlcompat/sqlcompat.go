// Package sqlcompat —— SQLite / MariaDB 双后端方言兼容层（issue #268：存储后端支持
// MariaDB，每个 sqlite 库对应一个 MariaDB database）。
//
// 设计（评论共识口径）：
//   - 同一 SQL 词形族双写：既有存储实现（repository docs / opslog ops / runtimestore rt_*
//     / secretstore secrets）的 DML 全部走本层薄包装（DB/Tx 重定向 Exec/Query 家族），
//     mariadb backend 在执行前把 sqlite 方言词形机械翻译为 MariaDB 等价词形——零逐句
//     改写（存量查询串零迁移），翻译规则单点可测（translate+Translator 单元测试覆盖）。
//   - DDL 不翻译：各存储的 MariaDB 建表路径显式书写（sqlite 的 TEXT DEFAULT ”/
//     AUTOINCREMENT/rowid 等 idiom 在 MariaDB 有真实类型约束——TEXT 无 DEFAULT、
//     AUTO_INCREMENT、rowid 缺席——机械翻译不可靠），见各包 mariadb.go。
//   - 事务/乐观锁语义等价：resourceVersion 乐观锁读改写走显式事务（MariaDB InnoDB
//     默认 REPEATABLE READ + 行锁；single-writer 串行队列不变——队列在 Go 侧，与
//     存储引擎无关）；sqlite 专属 DSN 参数（WAL/busy_timeout）仅 sqlite 路径拼接。
//   - 一库一名映射：PerDatabase 把部署侧基础 DSN（CORE_SYSTEM_DB_DSN=
//     user:pass@tcp(host)/docs）按目标库机械改写尾段 database 名——docs/ops/secrets
//     三库一一对应三个 MariaDB database（issue 对应关系段）。
package sqlcompat

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"time"

	// 纯 Go MariaDB/MySQL 驱动（issue #268 指名 go-sql-driver/mysql）。
	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite" // DriverName=sqlite（既有口径不变）
)

// Backend 存储后端词形（闭合集：sqlite | mariadb）。
type Backend string

const (
	SQLite  Backend = "sqlite"
	MariaDB Backend = "mariadb"
)

// DriverName 返回 backend 对应 database/sql 驱动注册名。
func (b Backend) DriverName() string {
	if b == MariaDB {
		return "mysql"
	}
	return "sqlite"
}

// Valid backend 闭合集校验（未知词形=调用方可见拒绝）。
func (b Backend) Valid() bool { return b == SQLite || b == MariaDB }

// Open 打开指定后端连接。dsn：sqlite=文件路径（或 file: DSN）；mariadb=go-sql-driver
// DSN（user:pass@tcp(host)/db）。mariadb 追加 multiStatements=true（建表迁移多语句
// Exec 同 sqlite 口径）与 utf8mb4 charset（正文含中文/emoji 不截断）。
func Open(b Backend, dsn string) (*DB, error) {
	if !b.Valid() {
		return nil, fmt.Errorf("sqlcompat: 未知后端 %q（闭合集=sqlite|mariadb）", string(b))
	}
	if b == MariaDB {
		sep := "?"
		if strings.Contains(dsn, "?") {
			sep = "&"
		}
		if !strings.Contains(dsn, "multiStatements=") {
			dsn += sep + "multiStatements=true"
			sep = "&"
		}
		if !strings.Contains(dsn, "charset=") {
			dsn += sep + "charset=utf8mb4,utf8"
		}
	}
	db, err := sql.Open(b.DriverName(), dsn)
	if err != nil {
		return nil, fmt.Errorf("sqlcompat: 打开 %s: %w", string(b), err)
	}
	return &DB{DB: db, Backend: b}, nil
}

// DB 存储句柄薄包装（嵌入 *sql.DB——既有调用面 Exec/Query/QueryRow 词形不变，
// 仅重定向到方言翻译入口；Begin 返回同口径 Tx 包装）。
type DB struct {
	*sql.DB
	Backend Backend
}

// Tx 事务薄包装（同 DB 翻译口径——事务内 DML 与裸执行同词形）。
type Tx struct {
	*sql.Tx
	Backend Backend
}

// Begin 开启事务（ MariaDB=标准 BEGIN——InnoDB 行锁/事务承担 sqlite 立即事务的
// 串行化职责；单写者串行队列仍在 Go 侧保证读改写不交错）。
func (d *DB) Begin() (*Tx, error) {
	tx, err := d.DB.Begin()
	if err != nil {
		return nil, err
	}
	return &Tx{Tx: tx, Backend: d.Backend}, nil
}

// IOTimeout 无 ctx 调用词形的隐式超时（issue #420 系统性收口）：runtimestore/opslog 的
// Query/Exec/QueryRow 均走无 ctx 词形——database/sql 连接池（单写者 pool=1）排队等待与
// 底层库 IO 都是无界的，任一滞留会把持锁写路径（RunLog.mu/TriggerHub.mu 下的 persistAppend）
// 挂死，连锁挂死 sweep/读面/人工控制面（prod 115 实证 >240s 零字节）。此包装把「无 ctx=无界」
// 收敛为有界 45s：到点返回错误（persistAppend 注记失败不翻转行为面），锁照常释放——
// 引擎诚实降级而非无限期挂死。显式 ctx 词形不受影响（调用方自持语义）。
const IOTimeout = 45 * time.Second

func timeoutCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), IOTimeout)
}

func (d *DB) Exec(query string, args ...any) (sql.Result, error) {
	ctx, cancel := timeoutCtx()
	defer cancel()
	return d.DB.ExecContext(ctx, SQL(d.Backend, query), args...)
}

func (d *DB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return d.DB.ExecContext(ctx, SQL(d.Backend, query), args...)
}

func (d *DB) Query(query string, args ...any) (*sql.Rows, error) {
	// 注意：Rows 的生命周期由 ctx 驱动——cancel 不能在 Query 返回即调用（否则遍历中断）。
	// 无 ctx 词形由调用方 defer rows.Close 兜底 + ctx 45s 硬顶（rows.Err 报错上抛）。
	ctx, cancel := context.WithTimeout(context.Background(), IOTimeout)
	go func() {
		// rows 关闭/遍历完成前 cancel 不能触发——用后台守卫：超时后 cancel 触发驱动中断，
		// 正常完成时 cancel 也只是无害调用。协程随查询结束即退（cancel 后 GC 回收）。
		<-time.After(IOTimeout)
		cancel()
	}()
	return d.DB.QueryContext(ctx, SQL(d.Backend, query), args...)
}

func (d *DB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return d.DB.QueryContext(ctx, SQL(d.Backend, query), args...)
}

func (d *DB) QueryRow(query string, args ...any) *sql.Row {
	ctx, cancel := timeoutCtx()
	defer cancel()
	return d.DB.QueryRowContext(ctx, SQL(d.Backend, query), args...)
}

func (d *DB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return d.DB.QueryRowContext(ctx, SQL(d.Backend, query), args...)
}

func (t *Tx) Exec(query string, args ...any) (sql.Result, error) {
	return t.Tx.Exec(SQL(t.Backend, query), args...)
}

func (t *Tx) Query(query string, args ...any) (*sql.Rows, error) {
	return t.Tx.Query(SQL(t.Backend, query), args...)
}

func (t *Tx) QueryRow(query string, args ...any) *sql.Row {
	return t.Tx.QueryRow(SQL(t.Backend, query), args...)
}

// SQL 方言翻译入口：sqlite 原样透传（既有行为零翻转）；mariadb 走 translate。
func SQL(b Backend, q string) string {
	if b != MariaDB {
		return q
	}
	return translate(q)
}

// ─────────────────────────────────────────────────────────────────────────────
// sqlite → MariaDB DML 词形翻译（机械、逐规则、可单测——不解析 SQL 语义，只认既有
// 存储实现里实际出现的有限词形族；新词形入族须先补规则+单测，缺口=驱动报错可见不静默）
// ─────────────────────────────────────────────────────────────────────────────

var (
	reInsertIgnorePrefix = regexp.MustCompile(`(?is)^\s*INSERT\s+INTO`)
	reDoNothing          = regexp.MustCompile(`(?is)\s*ON\s+CONFLICT\s*\([^)]*\)\s*DO\s+NOTHING`)
	reUpsert             = regexp.MustCompile(`(?is)\s*ON\s+CONFLICT\s*\([^)]*\)\s*DO\s+UPDATE\s+SET`)
	reExcludedPair       = regexp.MustCompile(`(?i)(\b[a-z_][a-z0-9_]*\s*=\s*)excluded\.([a-z_][a-z0-9_]*)`)
	reLenCastBlob        = regexp.MustCompile(`(?i)LENGTH\s*\(\s*CAST\s*\(\s*([a-z_][a-z0-9_]*)\s+AS\s+BLOB\s*\)\s*\)`)
	reInsertSelectWhere  = regexp.MustCompile(`(?is)^\s*INSERT\s+INTO[^;]*\bSELECT\b[^;]*\bWHERE\b`)
	reFromAbsent         = regexp.MustCompile(`(?is)\bFROM\b`)
	reWhere              = regexp.MustCompile(`(?is)\bWHERE\b`)
)

// translate 单条 DML 的 sqlite→MariaDB 词形翻译。规则族（既有实现全部 DML 逐条对账）：
//  1. INSERT OR IGNORE INTO → INSERT IGNORE INTO（追加幂等重放 noop 同语义）；
//  2. INSERT OR REPLACE INTO → REPLACE INTO（删旧插新 upsert 同语义）；
//  3. ON CONFLICT (k) DO UPDATE SET a=excluded.b,… → ON DUPLICATE KEY UPDATE a=VALUES(b),…
//     （MariaDB upsert 词形；excluded.* 逐对改写 VALUES()）；
//  4. ON CONFLICT (k) DO NOTHING → 剥离子句、INSERT INTO → INSERT IGNORE INTO；
//  5. INSERT … SELECT … WHERE NOT EXISTS（无 FROM）→ WHERE 前补 FROM DUAL
//     （MariaDB 无表 SELECT 带 WHERE 须 FROM DUAL）；
//  6. LENGTH(CAST(col AS BLOB)) → LENGTH(col)（MariaDB LENGTH 本就按字节计——CAST 兜底
//     是 sqlite 字符 LENGTH 的对冲，MariaDB 侧恒等词形）；
//  7. rowid → id（MariaDB 无 rowid——对应表 DDL 显式自增 id 列承担同序语义，见各包
//     mariadb.go；仅替换词素，不触碰带引号字面量——既有查询串不含 rowid 字面量）。
func translate(q string) string {
	out := strings.ReplaceAll(q, "INSERT OR IGNORE INTO", "INSERT IGNORE INTO")
	out = strings.ReplaceAll(out, "INSERT OR REPLACE INTO", "REPLACE INTO")
	if reDoNothing.MatchString(out) {
		out = reDoNothing.ReplaceAllString(out, "")
		out = reInsertIgnorePrefix.ReplaceAllString(out, "INSERT IGNORE INTO")
	}
	if reUpsert.MatchString(out) {
		out = reUpsert.ReplaceAllString(out, " ON DUPLICATE KEY UPDATE")
		out = reExcludedPair.ReplaceAllString(out, "${1}VALUES(${2})")
	}
	if reInsertSelectWhere.MatchString(out) && !reFromAbsent.MatchString(strings.SplitN(out, "WHERE", 2)[0]) {
		if loc := reWhere.FindStringIndex(out); loc != nil {
			out = out[:loc[0]] + "FROM DUAL " + out[loc[0]:]
		}
	}
	out = reLenCastBlob.ReplaceAllString(out, "LENGTH($1)")
	// rowid → id：仅裸词素替换（词边界由外部既有串保证——rowid 恒以独立词出现）。
	out = replaceWord(out, "rowid", "id")
	return strings.TrimSpace(out)
}

// replaceWord 全词替换（大小写敏感——既有查询串恒小写 rowid）。
func replaceWord(s, old, neu string) string {
	if !strings.Contains(s, old) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], old) && !isWordByte(at(s, i-1)) && !isWordByte(at(s, i+len(old))) {
			b.WriteString(neu)
			i += len(old)
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func at(s string, i int) byte {
	if i < 0 || i >= len(s) {
		return 0
	}
	return s[i]
}

func isWordByte(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// ─────────────────────────────────────────────────────────────────────────────
// 一库一名映射（issue #268 对应关系段：docs.db→database docs、ops.db→ops、
// secrets.db→secrets）
// ─────────────────────────────────────────────────────────────────────────────

// PerDatabase 把基础 DSN 的尾段 database 名机械改写为 target（基础 DSN 无 database 段
// 则直接追加）。user:pass@tcp(host)/docs + ops → user:pass@tcp(host)/ops。
// database 名合法性闸门：只允许 [A-Za-z0-9_]（防 DSN 注入——database 名来自代码常量，
// 闸门=防御纵深）。
func PerDatabase(baseDSN, target string) (string, error) {
	if target == "" || !isDBName(target) {
		return "", fmt.Errorf("sqlcompat: 非法 database 名 %q（只允许字母数字下划线）", target)
	}
	i := strings.LastIndex(baseDSN, "/")
	if i < 0 {
		return baseDSN + "/" + target, nil
	}
	tail := baseDSN[i+1:]
	if j := strings.IndexAny(tail, "?"); j >= 0 {
		return baseDSN[:i+1] + target + tail[j:], nil
	}
	return baseDSN[:i+1] + target, nil
}

func isDBName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

// Ping 探活（装配面自检用——连接参数/账号/库存在性缺口启动即可见）。
func (d *DB) Ping() error { return d.DB.Ping() }

// QuoteIdent 标识符引用（DDL 面 CREATE DATABASE 等动态词形用；防注入闸门同款校验先行）。
func QuoteIdent(name string) (string, error) {
	if !isDBName(name) {
		return "", fmt.Errorf("sqlcompat: 非法标识符 %q", name)
	}
	return "`" + name + "`", nil
}
