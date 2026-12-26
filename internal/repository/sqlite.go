// Package repository —— 文档库 sqlite 后端（--docs-backend sqlite；用户 2026-11-23 指示：
// 文档 storage 走 sqlite，Go sqlite 驱动）。设计依据：core_design/concepts/core.md
// （Repository 接口可换后端）、core_design/core/scheme.yaml runtime.storage.docs 口径
// （git 布局=导入导出格式）、instance 仓 runtime/ops-log.md（双轨分工收口段）。
//
// 取舍（本后端与 git 后端的关系，声明面见 scheme.yaml runtime.storage.docs）：
//   - 并存、单权威：部署选择其一为权威（--docs-backend git|sqlite，缺省 sqlite=root 默认；
//     git=兼容后端，非 root 部署可显式选择）；两后端同实现 Repository 接口（读/写/watch 语义一致）。
//   - 权威=内容面：sqlite 后端下 doc 表即文档内容权威（resourceVersion=乐观锁，
//     kind/scope/name=对象键）；git 布局降级为「导入导出格式」。
//   - 迁移路径：`--docs-backend sqlite --docs-db <path> --docs <旧git布局根>` 首次打开
//     空库时一次性种子导入（SeedFromLayout，保留各对象 resourceVersion；非空库不导入=幂等）。
//   - 写语义零迁移：串行写队列 + 乐观锁 + 幂等重入 noop + apply_log 双写钩子，与 git 后端
//     同一套校验（kind 注册闸门/scope 四层/命名规则/身份一致/canonical 比对/凭据来源闸门）。
package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sqlcompat"

	_ "modernc.org/sqlite" // 纯 Go sqlite 驱动（与 ops DB 同驱动；cored 单写者串行）
)

// SQLiteRepo 保留原类型名，供数据库后端共用校验、写队列、通知和审计。
// db 与 mongo 只初始化一个。常规写入经单 goroutine 串行队列
// （与 GitRepo 同范式）；文件库连接池放开为读侧并行（WAL 读者不阻塞写者；写者互斥由
// busy_timeout 兜底——单写者语义由串行队列保证，池只在读路径并行）；内存库恒串行
// （:memory: 每连接=独立库，池>1 即分裂）。mariadb 后端 DML 经 sqlcompat 方言层翻译
// （upsert/INSERT IGNORE/FROM DUAL 等形态单点可测），DDL 显式双形态（mariadb.go）。
type SQLiteRepo struct {
	mongo    *mongoStore // 与 SQLite/MariaDB 共用写队列、校验和通知
	db       *sqlcompat.DB
	maxConns int // 读连接池上限（1=内存库串行；>1=文件库 WAL 读侧并行——G-15 机械判据锚）
	sch      *scheme.Scheme
	opts     Options

	reqs chan *writeReq
	stop chan struct{}
	once sync.Once
	done chan struct{}

	mu   sync.Mutex
	subs map[chan string]struct{} // Watch 订阅分发（进程内写直通知——无外部进程可改库）

	backend sqlcompat.Backend // 存储后端形态（sqlite|mariadb——DDL/迁移分流锚）

	docVersion atomic.Uint64 // 文档提交代数：缓存键，每次提交后递增
}

// OpenSQLite 打开（必要时建表）文档库 sqlite 后端。dbPath 为空 → 进程内存库（仅探针/测试；
// 持久化部署显式传文件路径——docs DB=权威内容面，不可丢弃）。seedRoot 非空且库为空 →
// 一次性种子导入（git 布局 → doc 表，保留 resourceVersion）。
func OpenSQLite(dbPath string, sch *scheme.Scheme, opts *Options, seedRoot string) (*SQLiteRepo, error) {
	if sch == nil {
		return nil, errors.New("repository: 需 scheme 注册表（野对象闸门）")
	}
	path := dbPath
	if path == "" {
		path = ":memory:"
	} else if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	dsn := path
	if path != ":memory:" {
		if dir := filepath.Dir(path); dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("repository: 建 docs DB 目录 %s: %w", dir, err)
			}
		}
		dsn = sqliteDSN(path)
	}
	db, err := sqlcompat.Open(sqlcompat.SQLite, dsn)
	if err != nil {
		return nil, fmt.Errorf("repository: 打开 docs DB %s: %w", path, err)
	}
	r := &SQLiteRepo{
		db:      db,
		backend: sqlcompat.SQLite,
		sch:     sch,
		reqs:    make(chan *writeReq),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
		subs:    map[chan string]struct{}{},
	}
	// 连接池（G-15 读侧高性能）：文件库=WAL+busy_timeout（DSN pragma 每连接生效）+
	// 池放开——读多写少读面并行、写面仍单 goroutine 串行队列（单写者语义不变）；
	// 内存库恒 1（:memory: 多连接=多个独立库，池>1 即表分裂）。
	if path == ":memory:" {
		db.SetMaxOpenConns(1)
		r.maxConns = 1
	} else {
		db.SetMaxOpenConns(sqliteReadPool)
		db.SetMaxIdleConns(sqliteReadPool)
		r.maxConns = sqliteReadPool
	}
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
			fmt.Fprintf(os.Stderr, "repository: docs DB 种子导入 %d 对象（来自 %s；非空库不导入=幂等）\n", n, seedRoot)
		}
	}
	go r.processWrites()
	return r, nil
}

// sqliteDriver 驱动名（modernc.org/sqlite 注册名；与 opslog 包同驱动同进程注册一次）。
const sqliteDriver = "sqlite"

// sqliteDSN 文件库 DSN：WAL + busy_timeout + _txlock=immediate。_txlock 使 sql.Begin
// 以 BEGIN IMMEDIATE 起事务——事务开启即持写锁，事务内首条 SELECT 读到的现行行与随后的
// 翻页写入原子（loop-88 A 象修复：跨进程 read-modify-write TOCTOU——SELECT 事务外时，
// 他进程可在读与写之间翻页，同基 rv 双写双行/rv 回退/已删行复活；Git 后端以 HEAD 为基准
// 天然防竞，本参数补齐 SQLite 后端防御对称）。
func sqliteDSN(path string) string {
	return "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"
}

// sqliteReadPool 文件库读连接池上限（G-15 读侧高性能——WAL 模式读者不阻塞写者；写面单
// goroutine 串行队列=单写者，池只放大读路径并行度；busy_timeout=5000 兜底残余写互斥窗口）。
const sqliteReadPool = 4

func (r *SQLiteRepo) migrate() error {
	if err := r.InitBuiltins(); err != nil {
		return err
	}
	if r.backend == sqlcompat.MariaDB {
		return r.migrateMariaDB()
	}
	const ddl = `
CREATE TABLE IF NOT EXISTS doc (
	kind             TEXT NOT NULL,
	scope            TEXT NOT NULL,
	name             TEXT NOT NULL,
	content          TEXT NOT NULL,
	resource_version INTEGER NOT NULL DEFAULT 0,
	updated_at       TEXT NOT NULL,
	PRIMARY KEY (kind, scope, name)
);
CREATE INDEX IF NOT EXISTS doc_kind_scope ON doc(kind, scope);
CREATE TABLE IF NOT EXISTS doc_media_review (
	scope VARCHAR(255) NOT NULL,
	media_id VARCHAR(64) NOT NULL,
	reviewed_by VARCHAR(255) NOT NULL,
	reviewed_at VARCHAR(64) NOT NULL,
	PRIMARY KEY (scope, media_id)
);
CREATE TABLE IF NOT EXISTS doc_history (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	kind          TEXT NOT NULL,
	scope         TEXT NOT NULL,
	name          TEXT NOT NULL,
	rev           INTEGER NOT NULL,
	content       TEXT NOT NULL,
	applied_at    TEXT NOT NULL,
	field_manager TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS doc_history_key ON doc_history(kind, scope, name, rev);`
	if _, err := r.db.Exec(ddl); err != nil {
		return fmt.Errorf("repository: docs DB 建表: %w", err)
	}
	return nil
}

// Close 关停写队列（幂等：排空在途请求后处理器退出）并关闭连接。
func (r *SQLiteRepo) Close() error {
	r.once.Do(func() { close(r.stop) })
	<-r.done
	if r.mongo != nil {
		return r.mongo.close()
	}
	return r.db.Close()
}

func (r *SQLiteRepo) processWrites() {
	defer close(r.done)
	drain := func() (empty bool) {
		select {
		case req := <-r.reqs:
			r.serve(req)
			return false
		default:
			return true
		}
	}
	for {
		select {
		case req := <-r.reqs:
			r.serve(req)
		case <-r.stop:
			for !drain() {
			}
			return
		}
	}
}

func (r *SQLiteRepo) serve(req *writeReq) {
	var rv int64
	var action string
	var err error
	if req.rename != nil {
		err = r.applyRename(req)
		action = "rename"
	} else if req.del != nil {
		rv, err = r.applyDelete(req)
		action = "delete"
	} else {
		rv, action, err = r.applyWrite(req)
	}
	if req.rename != nil {
		req.resp <- writeResp{rv: rv, action: action, err: err}
		return
	}
	select {
	case req.resp <- writeResp{rv: rv, action: action, err: err}:
	case <-req.ctx.Done():
	}
}

// Delete 实现 ObjectDeleter（串行队列同通道；expectRV>0=乐观锁期望）。
// 删除=现行行移除 + doc_history 终态兜底行（rev=被删 rv、正文=库内原文；仅当该 rv 尚无账
// 行时补——每版一行的新口径下被删版本在写入时已入库，不重复插） +
// ops apply_log "deleted" 行 + watch 广播——删除也是账面动作（R-DOC-7 规则 4；
// workflow.md §9a bug 文档修复后删除即走此通路）。
func (r *SQLiteRepo) Delete(kind, scope, name string, expectRV int64, fieldManager, reasonRef string) (int64, error) {
	if fieldManager == "" {
		return 0, ErrNoFieldManager
	}
	req := &writeReq{
		del:    &deleteReq{kind: kind, scope: scope, name: name, expectRV: expectRV},
		fm:     fieldManager,
		reason: reasonRef,
		ctx:    context.Background(),
		resp:   make(chan writeResp, 1),
	}
	select {
	case r.reqs <- req:
	case <-r.stop:
		return 0, ErrClosed
	}
	resp := <-req.resp
	return resp.rv, resp.err
}

// applyDelete 删除事务（串行队列内）：键校验→现行行读取（缺席=ErrNotFound；期望 rv 不符=
// ConflictError）→doc_history 终态兜底行（该 rv 无账行才补）+现行行删除同事务→ops 双写+广播。
func (r *SQLiteRepo) applyDelete(req *writeReq) (int64, error) {
	d := req.del
	if _, err := objectKeyValidation(r.sch, d.kind, d.scope, d.name); err != nil {
		docType, ok := r.sch.LookupDocType(d.kind)
		if !errors.Is(err, ErrNotRegistered) || !ok || !docType.IsWorkTrace() {
			return 0, err
		}
		if _, scopeErr := scopeDir(d.scope); scopeErr != nil {
			return 0, scopeErr
		}
		if !nameSeg.MatchString(d.name) {
			return 0, fmt.Errorf("%w: 对象名 %q 不合命名规则（小写中划线）", ErrScope, d.name)
		}
	}
	if r.mongo != nil {
		return r.mongoDelete(req)
	}
	var storedRV int64
	var storedCanon string
	// L88-02（loop-88 A 象修复同轮）：现行行读取移入立即事务——删除判定的读与删原子；
	// 跨进程写面在本事务持锁期间不得插入翻页/复活行。
	tx, terr := r.db.Begin()
	if terr != nil {
		return 0, fmt.Errorf("repository: docs DB 事务: %w", terr)
	}
	var protected int
	if err := tx.QueryRow("SELECT count(*) FROM builtin_revision WHERE ref=? AND rev=1", d.kind+"/"+d.scope+"/"+d.name).Scan(&protected); err != nil {
		_ = tx.Rollback()
		return 0, err
	}
	if protected != 0 {
		_ = tx.Rollback()
		return 0, ErrBuiltin
	}
	if err := guardReferences(tx, d.kind, d.scope, d.name); err != nil {
		_ = tx.Rollback()
		return 0, err
	}
	err := tx.QueryRow(`SELECT content, resource_version FROM doc WHERE kind=? AND scope=? AND name=?`,
		d.kind, d.scope, d.name).Scan(&storedCanon, &storedRV)
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		r.logApply(&Object{Kind: d.kind, Scope: d.scope, Name: d.name}, 0, "delete-missing", req)
		return 0, fmt.Errorf("%w: %s/%s/%s", ErrNotFound, d.kind, d.scope, d.name)
	}
	if err != nil {
		_ = tx.Rollback()
		return 0, fmt.Errorf("repository: docs DB 查询: %w", err)
	}
	if d.expectRV > 0 && d.expectRV != storedRV {
		_ = tx.Rollback()
		r.logApply(&Object{Kind: d.kind, Scope: d.scope, Name: d.name}, storedRV, "conflict", req)
		return 0, &ConflictError{Kind: d.kind, Scope: d.scope, Name: d.name,
			Expected: d.expectRV, Current: storedRV}
	}
	// issue #23 每版一行口径：被删版本在写入时已落 doc_history 同 rev 行——删除不重复插，
	// 避免同 rev 双行破坏逐次账唯一性。仅当该 rv 无账行（历史库/种子导入前的旧数据）才补
	// 终态行兜底，保证「删掉的版本正文仍可考古」不破。条件插入与删除同事务，任一步失败同滚。
	if _, err := tx.Exec(`INSERT INTO doc_history
	(kind, scope, name, rev, content, applied_at, field_manager)
SELECT ?, ?, ?, ?, ?, ?, ? WHERE NOT EXISTS
	(SELECT 1 FROM doc_history WHERE kind=? AND scope=? AND name=? AND rev=?)`,
		d.kind, d.scope, d.name, storedRV, storedCanon, stampNow(), "console:delete:"+req.fm,
		d.kind, d.scope, d.name, storedRV); err != nil {
		_ = tx.Rollback()
		return 0, fmt.Errorf("repository: docs DB 删除留账: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM doc WHERE kind=? AND scope=? AND name=?`,
		d.kind, d.scope, d.name); err != nil {
		_ = tx.Rollback()
		return 0, fmt.Errorf("repository: docs DB 删除: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("repository: docs DB 提交: %w", err)
	}
	obj := &Object{Kind: d.kind, Scope: d.scope, Name: d.name}
	r.noteCommit(Object{Kind: d.kind, Scope: d.scope, Name: d.name})
	r.logApply(obj, storedRV, "deleted", req)
	r.broadcast(fmt.Sprintf("%d", storedRV))
	return storedRV, nil
}

// Write 提交写入（并发安全：单 goroutine 串行队列；语义与 GitRepo.Write 一致，
// concepts/revision.md——fm 为空拒绝、乐观锁、幂等重入 noop、盲写拒绝）。
// DocVersion returns a process-local counter bumped after every committed
// document mutation. Derived read caches use it alongside their own inputs.
func (r *SQLiteRepo) DocVersion() uint64 { return r.docVersion.Load() }

// noteCommit increments the derived-read cache generation before notifying
// metadata/index caches of one committed object.
func (r *SQLiteRepo) noteCommit(obj Object) {
	r.docVersion.Add(1)
	r.opts.committed(obj)
}

func (r *SQLiteRepo) Write(ctx context.Context, o *Object, fieldManager, reasonRef string) (int64, string, error) {
	if o != nil && ScopedRuntimeObject(o.Kind, o.Scope) && !DocumentAllowed(ctx, o.Scope, "write") {
		return 0, "", ErrNotFound
	}
	if fieldManager == "" {
		return 0, "", ErrNoFieldManager
	}
	if o == nil || o.Content == nil {
		return 0, "", fmt.Errorf("%w: 空内容", ErrContent)
	}
	req := &writeReq{
		o: &Object{Kind: o.Kind, Name: o.Name, Scope: o.Scope, ResourceVersion: o.ResourceVersion, CreateOnly: o.CreateOnly,
			Content: append([]byte(nil), o.Content...)},
		fm:     fieldManager,
		reason: reasonRef,
		ctx:    ctx,
		resp:   make(chan writeResp, 1),
	}
	select {
	case r.reqs <- req:
	case <-r.stop:
		return 0, "", ErrClosed
	case <-ctx.Done():
		return 0, "", ctx.Err()
	}
	select {
	case resp := <-req.resp:
		return resp.rv, resp.action, resp.err
	case <-ctx.Done():
		return 0, "", ctx.Err()
	}
}

// objectKeyValidation (kind, scope, name) 合法性闸门（与 git 后端 concretePath 同一套
// 语义：kind 注册 + scope 四层 + 命名规则 + storage 模板相容——模板只作语义闸门，
// sqlite 后端以 (kind, scope, name) 为键，不物化为路径）。
func objectKeyValidation(sch *scheme.Scheme, kind, scope, name string) (scheme.Kind, error) {
	k, err := sch.Lookup(kind)
	if err != nil {
		return k, fmt.Errorf("%w: %v", ErrNotRegistered, err)
	}
	if scope == "" {
		return k, fmt.Errorf("%w: 写入/读取 %s 需显式 scope", ErrScope, k.Name)
	}
	if _, err := scopeDir(scope); err != nil {
		return k, err
	}
	if !nameSeg.MatchString(name) {
		return k, fmt.Errorf("%w: 对象名 %q 不合命名规则（小写中划线）", ErrScope, name)
	}
	if _, err := storagePatterns(k, scope, name, true); err != nil {
		return k, err // 模板相容性闸门（与 git 后端同判——scope/name 组合必须可寻址）
	}
	return k, nil
}

func (r *SQLiteRepo) applyWrite(req *writeReq) (int64, string, error) {
	// 出队即事务：SQL 读写脱离调用方 ctx（提交中不可中断，与 git 落盘段同口径）。
	o := req.o
	if err := req.ctx.Err(); err != nil {
		return 0, "", err
	}
	if _, err := objectKeyValidation(r.sch, o.Kind, o.Scope, o.Name); err != nil {
		return 0, "", err
	}
	// 入向文档校验：可解析 + 身份一致 + 凭据来源闸门（与 git 后端同一套）。
	inDoc, inContainer, inBody, inMD, err := splitDoc(o.Content)
	if err != nil {
		return 0, "", err
	}
	inMeta, err := metaOf(inContainer)
	if err != nil {
		return 0, "", err
	}
	if inMeta.Name != "" && inMeta.Name != o.Name {
		return 0, "", fmt.Errorf("%w: metadata.name=%q 与对象名 %q 不符", ErrIdentity, inMeta.Name, o.Name)
	}
	if inMeta.Scope != "" && inMeta.Scope != o.Scope {
		return 0, "", fmt.Errorf("%w: metadata.scope=%q 与 scope %q 不符", ErrIdentity, inMeta.Scope, o.Scope)
	}
	inCanon, err := canonicalWithoutRV(o.Content)
	if err != nil {
		return 0, "", err
	}
	if err := checkCredentialSource(o.Kind, inDoc); err != nil {
		return 0, "", err
	}

	if r.mongo != nil {
		return r.mongoWrite(req, inCanon, false, func(rv int64) ([]byte, error) {
			if err := setResourceVersion(inContainer, rv); err != nil {
				return nil, err
			}
			return encodeDoc(inDoc, inBody, inMD)
		})
	}
	// L88-02/L88-01（loop-88 A 象修复）：SELECT 移入立即事务——BEGIN IMMEDIATE 即持写锁，
	// 读到的现行行与翻页写入原子；跨进程第二写面（共享同一 docs 库的 authority/执行体）
	// 在本事务持锁期间被拒（busy_timeout 等锁/超时重试），杜绝「读到基线 rv→他进程翻页→
	// 陈旧基线覆盖提交」的 TOCTOU 窗口（防御与 Git 后端 HEAD 基准对称）。
	var storedRV int64
	var storedCanon string
	tx, terr := r.db.Begin()
	if terr != nil {
		return 0, "", fmt.Errorf("repository: docs DB 事务: %w", terr)
	}
	err = tx.QueryRow(`SELECT content, resource_version FROM doc WHERE kind=? AND scope=? AND name=?`,
		o.Kind, o.Scope, o.Name).Scan(&storedCanon, &storedRV)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return 0, "", fmt.Errorf("repository: docs DB 查询: %w", err)
	}
	action, err := planDocWrite(o, inCanon, storedCanon, storedRV, err == nil, false)
	if err != nil || action == "noop" {
		_ = tx.Rollback()
		var conflict *ConflictError
		if errors.As(err, &conflict) {
			r.logApply(o, storedRV, "conflict", req)
		}
		if action == "noop" {
			r.logApply(o, storedRV, "noop", req)
			return storedRV, action, nil
		}
		return 0, "", err
	}
	newRV := storedRV + 1
	defer tx.Rollback()
	if err := setResourceVersion(inContainer, newRV); err != nil {
		return 0, "", err
	}
	out, err := encodeDoc(inDoc, inBody, inMD)
	if err != nil {
		return 0, "", err
	}
	// 权威入库 + 逐次正文历史捕获同事务（事务上方已开——SELECT 与写入原子，loop-88 A 象
	// 修复）：每次「产生新版本」的写（create/update，含回滚/fromDraft 等特殊语义的 apply）
	// 都把本次产生的新版本正文落 doc_history 一行——
	//   rev=本次产生的新 resourceVersion、正文=入库原文逐字节、field_manager=本次写者、
	//   applied_at=入库时刻（issue #23：旧口径只记「被替换版本」导致当前版本 rv 在逐次账
	//   缺席——回滚写 rv=4 查无对应行；改为每版一行后「每次改动都有一行账」，回滚写同样
	//   落 rev=4 行，账面不再断环）。
	// 再 upsert 现行行；任一步失败同滚——不产生「现行已翻页、历史缺席该 rv 行」的缺口。
	// noop/conflict 不落（无新版本产生，本就不该有行）。现行行仍在 doc 表（rv 反写行在册，
	// RevContent 现行命中优先读 doc；历史 rv 读 doc_history 同 rev 行——两源正文逐字节同源）。
	if _, err := tx.Exec(`INSERT INTO doc_history
	(kind, scope, name, rev, content, applied_at, field_manager)
VALUES (?, ?, ?, ?, ?, ?, ?)`,
		o.Kind, o.Scope, o.Name, newRV, string(out), stampNow(), req.fm); err != nil {
		_ = tx.Rollback()
		return 0, "", fmt.Errorf("repository: docs DB 历史落行: %w", err)
	}
	if _, err := tx.Exec(`INSERT INTO doc (kind, scope, name, content, resource_version, updated_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (kind, scope, name) DO UPDATE SET
	content=excluded.content, resource_version=excluded.resource_version, updated_at=excluded.updated_at`,
		o.Kind, o.Scope, o.Name, string(out), newRV, stampNow()); err != nil {
		_ = tx.Rollback()
		return 0, "", fmt.Errorf("repository: docs DB 入库: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, "", fmt.Errorf("repository: docs DB 提交: %w", err)
	}
	r.noteCommit(Object{Kind: o.Kind, Scope: o.Scope, Name: o.Name, ResourceVersion: newRV, Content: out})
	r.logApply(o, newRV, "ok", req)
	r.broadcast(fmt.Sprintf("%d", newRV))
	return newRV, action, nil
}

// planDocWrite 在事务中比较已存版本和规范正文，SQL 与 MongoDB 共用同一冲突判定。
func planDocWrite(o *Object, canon, stored string, rv int64, exists, unversioned bool) (string, error) {
	conflict := &ConflictError{Kind: o.Kind, Scope: o.Scope, Name: o.Name, Expected: o.ResourceVersion, Current: rv}
	if !exists {
		if unversioned {
			return "", ErrNotFound
		}
		if o.ResourceVersion != 0 {
			return "", conflict
		}
		return "create", nil
	}
	if !unversioned && o.CreateOnly {
		return "", ErrAlreadyExists
	}
	if unversioned && rv != 0 {
		return "", conflict
	}
	cur, err := canonicalWithoutRV([]byte(stored))
	if err != nil {
		return "", fmt.Errorf("repository: docs DB 现行内容解析: %w", err)
	}
	if canon == cur {
		return "noop", nil
	}
	if !unversioned && o.ResourceVersion == 0 {
		return "", fmt.Errorf("%w: %s/%s/%s 现版本 %d", ErrAlreadyExists, o.Kind, o.Scope, o.Name, rv)
	}
	if o.ResourceVersion != rv {
		return "", conflict
	}
	return "update", nil
}

// logApply ops DB 双写钩子（与 GitRepo.logApply 同契约：ok/noop/conflict 行，ops-log.md §2）。
func (r *SQLiteRepo) logApply(o *Object, rv int64, result string, req *writeReq) {
	if r.opts.Ops == nil || ScopedRuntimeObject(o.Kind, o.Scope) {
		return
	}
	_ = r.opts.Ops.AppendApply(opslog.ApplyLog{
		Ts: time.Now(), FieldManager: req.fm, Obj: fmt.Sprintf("%s/%s/%s", o.Kind, o.Scope, o.Name),
		ResourceVersion: rv, Result: result, ReasonRef: req.reason,
	})
}

func stampNow() string { return time.Now().UTC().Format(time.RFC3339Nano) }
