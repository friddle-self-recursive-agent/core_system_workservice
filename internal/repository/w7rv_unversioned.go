// w7rv_unversioned.go —— issue #104：SQLite 后端「出厂 rv=0 对象」首次写入能力。
//
// 既有 SQLiteRepo.applyWrite 的盲写守卫对「库内 rv>0 + 请求 rv=0」是正确的，
// 但它把「库内 rv=0」（出厂即入库、未经历 create 的对象）也一并拒绝，
// 而携带 rv=1 又会与库内 0 冲突——Scheme/builtin/default 因此无法 Apply。
// 本文件不修改 applyWrite，另开一个**显式准入**的写能力：仅接受库内 rv=0 的
// 对象做一次 0→1 更新，仍走同一张 doc/doc_history 表、同一套校验与 ops 双写。
package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

var _ UnversionedWriter = (*SQLiteRepo)(nil)
var _ rvReader = (*SQLiteRepo)(nil)

// GetRV 从 doc 表权威列直读 resourceVersion（而非从正文 metadata 解析——
// Scheme 正文为保注释/镜像逐字节不含 rv 行，Get() 投影恒 0）。供 rv 准入包装判库内现值。
func (r *SQLiteRepo) GetRV(ctx context.Context, kind, scope, name string) (int64, error) {
	if !documentReadable(ctx, kind, scope) {
		return 0, ErrNotFound
	}
	if _, err := objectKeyValidation(r.sch, kind, scope, name); err != nil {
		return 0, err
	}
	if r.mongo != nil {
		row, err := r.mongo.current(ctx, docKey(kind, scope, name))
		return row.RV, err
	}
	var rv int64
	err := r.db.QueryRow(`SELECT resource_version FROM doc WHERE kind=? AND scope=? AND name=?`,
		kind, scope, name).Scan(&rv)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w: %s/%s/%s", ErrNotFound, kind, scope, name)
	}
	if err != nil {
		return 0, fmt.Errorf("repository: docs DB 读取版本: %w", err)
	}
	return rv, nil
}

// WriteUnversioned 对库内 rv=0 的未版本化对象执行首次写入（0→1），带明确 fieldManager
// 与 apply_log "ok" 留痕；库内已版本化(rv>0) 则拒绝并返回 ConflictError，
// 不绕过既有乐观锁。字段校验/凭据闸门/内容规范化与 applyWrite 同口径，
// 事务为 BEGIN IMMEDIATE（sqliteDSN 的 _txlock 参数）——SELECT 与翻页写入原子。
func (r *SQLiteRepo) WriteUnversioned(ctx context.Context, o *Object, fieldManager, reasonRef string) (int64, string, error) {
	if fieldManager == "" {
		return 0, "", ErrNoFieldManager
	}
	if o == nil || o.Content == nil {
		return 0, "", fmt.Errorf("%w: 空内容", ErrContent)
	}
	if o.ResourceVersion != 0 {
		return 0, "", fmt.Errorf("repository: 未版本化首次写入不接受 rv=%d（请用 Write 走乐观锁）", o.ResourceVersion)
	}
	if r == nil || (r.db == nil && r.mongo == nil) {
		return 0, "", ErrClosed
	}
	req := &writeReq{o: o, fm: fieldManager, reason: reasonRef, ctx: ctx}

	if _, err := objectKeyValidation(r.sch, o.Kind, o.Scope, o.Name); err != nil {
		return 0, "", err // 未知 kind / 非法 scope / 模板不相容在此拒绝
	}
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
		if ScopedRuntimeObject(o.Kind, o.Scope) && !DocumentAllowed(ctx, o.Scope, "write") {
			return 0, "", ErrNotFound
		}
		return r.mongoWrite(req, inCanon, true, func(rv int64) ([]byte, error) {
			if o.Kind == schemelib.KindScheme {
				return o.Content, nil
			}
			if err := setResourceVersion(inContainer, rv); err != nil {
				return nil, err
			}
			return encodeDoc(inDoc, inBody, inMD)
		})
	}
	tx, err := r.db.Begin()
	if err != nil {
		return 0, "", fmt.Errorf("repository: docs DB 事务: %w", err)
	}
	var storedCanon string
	var storedRV int64
	if err := tx.QueryRow(`SELECT content, resource_version FROM doc WHERE kind=? AND scope=? AND name=?`,
		o.Kind, o.Scope, o.Name).Scan(&storedCanon, &storedRV); err != nil {
		_ = tx.Rollback()
		if errors.Is(err, sql.ErrNoRows) {
			return 0, "", fmt.Errorf("%w: %s/%s/%s", ErrNotFound, o.Kind, o.Scope, o.Name)
		}
		return 0, "", fmt.Errorf("repository: docs DB 查询: %w", err)
	}
	if storedRV != 0 {
		_ = tx.Rollback()
		r.logApply(o, storedRV, "conflict", req) //
		return 0, "", &ConflictError{Kind: o.Kind, Scope: o.Scope, Name: o.Name,
			Expected: 0, Current: storedRV}
	}
	cur, err := canonicalWithoutRV([]byte(storedCanon))
	if err != nil {
		_ = tx.Rollback()
		return 0, "", fmt.Errorf("repository: docs DB 现行内容解析: %w", err)
	}
	if inCanon == cur {
		_ = tx.Rollback()
		r.logApply(o, storedRV, "noop", req) // 幂等重入：内容一致零提交
		return storedRV, "noop", nil
	}

	newRV := storedRV + 1 // 恒为 1（仅此一处翻页）
	var out []byte
	if o.Kind == schemelib.KindScheme {
		out = o.Content // 与 applyWrite 同口径：Scheme 正文逐字节保留（镜像字节比对）
	} else {
		if err := setResourceVersion(inContainer, newRV); err != nil {
			_ = tx.Rollback()
			return 0, "", err
		}
		out, err = encodeDoc(inDoc, inBody, inMD)
		if err != nil {
			_ = tx.Rollback()
			return 0, "", err
		}
	}
	if _, err := tx.Exec(`INSERT INTO doc_history
	(kind, scope, name, rev, content, applied_at, field_manager)
VALUES (?, ?, ?, ?, ?, ?, ?)`,
		o.Kind, o.Scope, o.Name, newRV, string(out), stampNow(), fieldManager); err != nil {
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
	r.logApply(o, newRV, "ok", req)
	r.broadcast(fmt.Sprintf("%d", newRV))
	return newRV, "update", nil
}
