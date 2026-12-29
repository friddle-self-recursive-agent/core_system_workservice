// draft.go —— 草稿缓存持久化面（ops-log.md §2 draft 表；v0.67 同源锚/作废留痕）。
// R-ENG-7 拆分：opslog.go 已接近 800 行，草稿行读写（含 anchor/superseded_* 映射）独立成件；
// 本包不 import draft 包（两叶解耦），字段映射由装配方（cmd/cored）完成。
package opslog

import (
	"errors"
	"fmt"
	"time"
)

// DraftRow draft 表一行（ops-log.md §2）：草稿缓存的持久化面（--ops-db 持久化部署）。
// 草稿不是文档面（无 Revision，git 权威不受碰）也不是操作流水——它是「待发布稿」缓存，
// 落 ops DB 是部署决策（可丢弃可重建：丢草稿=丢待确认编辑，可重放；不碰文档面权威性）。
// 本包不 import draft 包（两叶解耦）：draft 包定义同名语义的 Persistence 消费方接口，
// 字段映射由装配方（cmd/cored）完成。
type DraftRow struct {
	BaseSHA      string
	Kind         string
	Scope        string
	Name         string
	Content      []byte
	FieldManager string
	ReasonRef    string
	Summary      string // 会话 draft 的 LLM 中文小结
	BaseRV       int64
	// v0.67（req-proposal-discuss-and-reapply）：同源锚与作废留痕。Anchor 空=按对象键退化；
	// SupersededBy 非空=已作废（stale 物理保留可审计，apply 面 409 拒绝）。
	Anchor          string
	SupersededBy    string
	SupersededAt    time.Time
	SupersedeReason string
	SupersedeBy     string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// UpsertDraft 写穿一条草稿（draft 表；同键覆盖=最新代改稿，CreatedAt 由调用方定格）。
// 不属于冻结 Store 接口——草稿持久化是部署决策（--ops-db 持久化面），具体实现方法。
func (s *SQLiteStore) UpsertDraft(r DraftRow) error {
	if r.Kind == "" || r.Scope == "" || r.Name == "" {
		return errors.New("opslog: draft 行需 kind、scope、name")
	}
	if r.FieldManager == "" || len(r.Content) == 0 {
		return errors.New("opslog: draft 行需 field_manager 与非空 content")
	}
	const q = `INSERT INTO draft (kind, scope, name, content, field_manager, reason_ref, summary, base_rv, base_sha,
	anchor, superseded_by, superseded_at, supersede_reason, supersede_by, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (kind, scope, name) DO UPDATE SET
	content=excluded.content, field_manager=excluded.field_manager, reason_ref=excluded.reason_ref,
	summary=excluded.summary, base_rv=excluded.base_rv, base_sha=excluded.base_sha,
	anchor=excluded.anchor, superseded_by=excluded.superseded_by, superseded_at=excluded.superseded_at,
	supersede_reason=excluded.supersede_reason, supersede_by=excluded.supersede_by,
	updated_at=excluded.updated_at` // created_at 不动——首次写入定格
	_, err := s.db.Exec(q, r.Kind, r.Scope, r.Name, string(r.Content), r.FieldManager, r.ReasonRef,
		r.Summary, r.BaseRV, r.BaseSHA, r.Anchor, r.SupersededBy, stampOptional(r.SupersededAt),
		r.SupersedeReason, r.SupersedeBy, stamp(r.CreatedAt), stamp(r.UpdatedAt))
	if err != nil {
		return fmt.Errorf("opslog: 落 draft(%s/%s/%s): %w", r.Kind, r.Scope, r.Name, err)
	}
	return nil
}

// DeleteDraft 删一条草稿；键不存在=幂等成功（0 行受影响不算错——缓存/存储短暂不一致时写穿不放大）。
func (s *SQLiteStore) DeleteDraft(kind, scope, name string) error {
	if _, err := s.db.Exec(`DELETE FROM draft WHERE kind = ? AND scope = ? AND name = ?`, kind, scope, name); err != nil {
		return fmt.Errorf("opslog: 删 draft(%s/%s/%s): %w", kind, scope, name, err)
	}
	return nil
}

// ListDrafts 全量草稿行（按对象键排序——确定性恢复，机械对账可复现）。
func (s *SQLiteStore) ListDrafts() ([]DraftRow, error) {
	const q = `SELECT kind, scope, name, content, field_manager, reason_ref, summary, base_rv, base_sha,
	anchor, superseded_by, superseded_at, supersede_reason, supersede_by, created_at, updated_at
FROM draft ORDER BY kind, scope, name`
	rows, err := s.db.Query(q)
	if err != nil {
		return nil, fmt.Errorf("opslog: 查询 draft: %w", err)
	}
	defer rows.Close()
	var out []DraftRow
	for rows.Next() {
		var r DraftRow
		var content, supersededAt, created, updated string
		if err := rows.Scan(&r.Kind, &r.Scope, &r.Name, &content, &r.FieldManager,
			&r.ReasonRef, &r.Summary, &r.BaseRV, &r.BaseSHA, &r.Anchor, &r.SupersededBy, &supersededAt,
			&r.SupersedeReason, &r.SupersedeBy, &created, &updated); err != nil {
			return nil, fmt.Errorf("opslog: 读 draft 行: %w", err)
		}
		r.Content = []byte(content)
		if supersededAt != "" {
			if r.SupersededAt, err = time.Parse(time.RFC3339Nano, supersededAt); err != nil {
				return nil, fmt.Errorf("opslog: draft.superseded_at 解析 %q: %w", supersededAt, err)
			}
		}
		if r.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
			return nil, fmt.Errorf("opslog: draft.created_at 解析 %q: %w", created, err)
		}
		if r.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated); err != nil {
			return nil, fmt.Errorf("opslog: draft.updated_at 解析 %q: %w", updated, err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CountDraft 草稿行数（诊断与恢复探针用）。
func (s *SQLiteStore) CountDraft() (int, error) {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM draft`).Scan(&n); err != nil {
		return 0, fmt.Errorf("opslog: 统计 draft: %w", err)
	}
	return n, nil
}

// CountActiveDraftsExcept excludes session drafts from the review patrol.
// CountDraft remains the total number of persisted rows for diagnostics.
func (s *SQLiteStore) CountActiveDraftsExcept(manager string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM draft WHERE superseded_by = '' AND field_manager <> ?`, manager).Scan(&n)
	return n, err
}

// stampOptional 可空时间戳：零值=空串（未作废/无该留痕）；否则 UTC RFC3339Nano。
func stampOptional(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}
