package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sqlcompat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sysref"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// RenameChange describes one current object in a reviewed system rename. From
// carries the expected version. A nil To removes a generated projection while
// retaining its old-key history; other changes create a new key or update an
// existing key. History is never rewritten to pretend that old IDs never existed.
type RenameChange struct {
	From Object
	To   *Object
}

// SystemRenamer is an optional, atomic database capability. The caller must
// preview all changes and use a digest before invoking it. Backends without a
// transaction must not expose the capability.
type SystemRenamer interface {
	RenameSupported() bool
	RenameSystem(context.Context, string, string, []RenameChange, Object, string) error
}

type renameReq struct {
	old, next string
	changes   []RenameChange
	receipt   Object
}

func (r *SQLiteRepo) RenameSupported() bool {
	return r != nil && (r.mongo != nil || r.db != nil && r.db.Backend == sqlcompat.SQLite)
}

// RenameSystem enters the same single-writer queue as Write and Delete. The
// SQL or MongoDB transaction checks every source revision and destination
// before changing anything, so a stale preview never partially migrates data.
func (r *SQLiteRepo) RenameSystem(ctx context.Context, old, next string, changes []RenameChange, receipt Object, fieldManager string) error {
	if !r.RenameSupported() {
		return errors.New("repository: 当前后端不支持安全的系统更名事务")
	}
	if fieldManager == "" {
		return ErrNoFieldManager
	}
	if old == "" || next == "" || old == next || len(changes) == 0 {
		return errors.New("repository: 无效的系统更名计划")
	}
	if err := r.ensureSessionConfigTables(ctx); err != nil {
		return fmt.Errorf("repository: 无法核查会话方案: %w", err)
	}
	copyChanges := make([]RenameChange, len(changes))
	for i, c := range changes {
		copyChanges[i].From = c.From
		copyChanges[i].From.Content = append([]byte(nil), c.From.Content...)
		if c.To != nil {
			to := *c.To
			to.Content = append([]byte(nil), to.Content...)
			copyChanges[i].To = &to
		}
	}
	receipt.Content = append([]byte(nil), receipt.Content...)
	req := &writeReq{rename: &renameReq{old: old, next: next, changes: copyChanges, receipt: receipt}, fm: fieldManager,
		reason: renameKey(receipt), ctx: ctx, resp: make(chan writeResp, 1)}
	select {
	case r.reqs <- req:
	case <-r.stop:
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
	// Once enqueued, wait for the transaction outcome even if the request is
	// cancelled. Returning early could report failure while commit continues.
	return (<-req.resp).err
}

func renameKey(o Object) string { return o.Kind + "/" + o.Scope + "/" + o.Name }

// SessionConfigRenameBlockers reports scope overrides and declared references
// kept outside the object store. They must be migrated before an atomic object
// rename so the new system does not silently lose its session scheme.
func SessionConfigRenameBlockers(cfg SessionConfig, old string) []string {
	var blockers []string
	oldScope := func(value string) bool { return value == old || strings.HasPrefix(value, old+"/") }
	oldRef := func(value string) bool {
		if value == "system://"+old || strings.HasPrefix(value, "system://"+old+"/") || oldScope(value) {
			return true
		}
		parts := strings.Split(value, "/")
		return sysref.Valid(value) && len(parts) >= 3 && parts[1] == old
	}
	checkStage := func(label string, stage SessionStageScheme) {
		if oldScope(stage.Scope) {
			blockers = append(blockers, label+" 仍声明旧作用域 "+stage.Scope)
		}
		if oldRef(stage.LLM.Provider) {
			blockers = append(blockers, label+" 仍引用旧系统 Provider")
		}
		for _, ref := range append(append([]string(nil), stage.LLM.RuleRefs...), stage.LLM.FewShot...) {
			if oldRef(ref) {
				blockers = append(blockers, label+" 仍引用旧系统 "+ref)
			}
		}
	}
	if oldRef(cfg.Provider) {
		blockers = append(blockers, "会话默认 Provider 仍引用旧系统")
	}
	for _, stage := range cfg.Scheme {
		checkStage("会话默认阶段 "+stage.ID, stage)
	}
	for scope, stages := range cfg.ScopeScheme {
		if oldScope(scope) {
			blockers = append(blockers, "会话方案仍按旧作用域登记 "+scope)
		}
		for _, stage := range stages {
			checkStage("会话作用域 "+scope+" 阶段 "+stage.ID, stage)
		}
	}
	sort.Strings(blockers)
	return blockers
}

func renameSessionConfigRow(row sessionRow, old string) error {
	var cfg SessionConfig
	if strings.TrimSpace(row.StageScheme) != "" {
		if err := json.Unmarshal([]byte(row.StageScheme), &cfg.Scheme); err != nil {
			return fmt.Errorf("repository: 会话方案无法解析: %w", err)
		}
	}
	if strings.TrimSpace(row.ScopeScheme) != "" {
		if err := json.Unmarshal([]byte(row.ScopeScheme), &cfg.ScopeScheme); err != nil {
			return fmt.Errorf("repository: 会话作用域方案无法解析: %w", err)
		}
	}
	if blockers := SessionConfigRenameBlockers(cfg, old); len(blockers) > 0 {
		return fmt.Errorf("repository: %s", blockers[0])
	}
	return nil
}

func checkRenameSessionConfigSQL(tx interface {
	QueryRow(string, ...any) *sql.Row
}, old string) error {
	var row sessionRow
	err := tx.QueryRow(`SELECT provider, stage_scheme, scope_scheme FROM session_config WHERE id=1`).Scan(&row.Provider, &row.StageScheme, &row.ScopeScheme)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("repository: 无法核查会话方案: %w", err)
	}
	return renameSessionConfigRow(row, old)
}

func validateRenameChanges(r *SQLiteRepo, request *renameReq) (map[string]bool, error) {
	sources, targets := map[string]bool{}, map[string]bool{}
	root := false
	for _, c := range request.changes {
		from := c.From
		if (from.Scope == request.old || strings.HasPrefix(from.Scope, request.old+"/")) && strings.Contains(string(from.Content), "secret:document/") {
			return nil, errors.New("repository: 旧作用域文档秘密须先处理")
		}
		if _, err := objectKeyValidation(r.sch, from.Kind, from.Scope, from.Name); err != nil {
			return nil, err
		}
		if from.ResourceVersion < 1 || sources[renameKey(from)] {
			return nil, errors.New("repository: 更名源版本缺失或重复")
		}
		sources[renameKey(from)] = true
		if from.Kind == schemelib.KindServiceDesc && from.Scope == request.old && from.Name == request.old {
			root = true
		}
		if c.To == nil {
			if from.Kind != schemelib.KindDoc || !strings.HasPrefix(from.Name, "sync-") {
				return nil, errors.New("repository: 仅受管同步页可在更名时清除")
			}
			continue
		}
		to := c.To
		if _, err := objectKeyValidation(r.sch, to.Kind, to.Scope, to.Name); err != nil {
			return nil, err
		}
		if targets[renameKey(*to)] {
			return nil, errors.New("repository: 更名目标键重复")
		}
		targets[renameKey(*to)] = true
		_, container, _, _, err := splitDoc(to.Content)
		if err != nil {
			return nil, err
		}
		meta, err := metaOf(container)
		if err != nil || meta.Name != to.Name || meta.Scope != to.Scope {
			return nil, ErrIdentity
		}
	}
	if !root || !targets[schemelib.KindServiceDesc+"/"+request.next+"/"+request.next] {
		return nil, errors.New("repository: 更名计划缺少系统声明迁移")
	}
	rec := request.receipt
	if rec.Kind != schemelib.KindChangePlan || rec.Scope != request.old || !strings.HasPrefix(rec.Name, "change-") || rec.ResourceVersion != 0 || len(rec.Content) == 0 {
		return nil, errors.New("repository: 更名完成回执无效")
	}
	_, container, _, _, err := splitDoc(rec.Content)
	if err != nil {
		return nil, err
	}
	meta, err := metaOf(container)
	if err != nil || meta.Name != rec.Name || meta.Scope != rec.Scope {
		return nil, ErrIdentity
	}
	return sources, nil
}

func renamedContent(to *Object, rv int64) ([]byte, error) {
	doc, container, body, markdown, err := splitDoc(to.Content)
	if err != nil {
		return nil, err
	}
	if err := setResourceVersion(container, rv); err != nil {
		return nil, err
	}
	return encodeDoc(doc, body, markdown)
}

type renameStored struct {
	content string
	rv      int64
}

func (r *SQLiteRepo) applyRename(req *writeReq) error {
	if err := req.ctx.Err(); err != nil {
		return err
	}
	request := req.rename
	sources, err := validateRenameChanges(r, request)
	if err != nil {
		return err
	}
	if r.mongo != nil {
		return r.mongoRename(req, sources)
	}
	tx, err := r.db.Begin()
	if err != nil {
		return fmt.Errorf("repository: 更名事务: %w", err)
	}
	defer tx.Rollback()
	if err := checkRenameSessionConfigSQL(tx, request.old); err != nil {
		return err
	}
	stored := map[string]renameStored{}
	var receiptCount int
	rec := request.receipt
	if err := tx.QueryRow(`SELECT count(*) FROM doc WHERE kind=? AND scope=? AND name=?`, rec.Kind, rec.Scope, rec.Name).Scan(&receiptCount); err != nil {
		return err
	}
	if receiptCount != 0 {
		return fmt.Errorf("repository: 更名回执已存在: %s", renameKey(rec))
	}
	if err := tx.QueryRow(`SELECT count(*) FROM doc_history WHERE kind=? AND scope=? AND name=?`, rec.Kind, rec.Scope, rec.Name).Scan(&receiptCount); err != nil {
		return err
	}
	if receiptCount != 0 {
		return fmt.Errorf("repository: 更名回执有历史记录: %s", renameKey(rec))
	}
	for _, c := range request.changes {
		var row renameStored
		from := c.From
		err := tx.QueryRow(`SELECT content, resource_version FROM doc WHERE kind=? AND scope=? AND name=?`, from.Kind, from.Scope, from.Name).Scan(&row.content, &row.rv)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: %s", ErrNotFound, renameKey(from))
		}
		if err != nil {
			return err
		}
		if row.rv != from.ResourceVersion {
			return &ConflictError{Kind: from.Kind, Scope: from.Scope, Name: from.Name, Expected: from.ResourceVersion, Current: row.rv}
		}
		if row.content != string(from.Content) {
			return fmt.Errorf("repository: 更名源正文已变化: %s", renameKey(from))
		}
		stored[renameKey(from)] = row
		if c.To != nil && renameKey(from) != renameKey(*c.To) {
			var count int
			to := c.To
			if err := tx.QueryRow(`SELECT count(*) FROM doc WHERE kind=? AND scope=? AND name=?`, to.Kind, to.Scope, to.Name).Scan(&count); err != nil {
				return err
			}
			if count != 0 && !sources[renameKey(*to)] {
				return fmt.Errorf("repository: 更名目标已存在: %s", renameKey(*to))
			}
			if err := tx.QueryRow(`SELECT count(*) FROM doc_history WHERE kind=? AND scope=? AND name=?`, to.Kind, to.Scope, to.Name).Scan(&count); err != nil {
				return err
			}
			if count != 0 {
				return fmt.Errorf("repository: 更名目标有历史记录: %s", renameKey(*to))
			}
		}
	}
	// Remove all old keys before inserting new ones. Old history remains under
	// the old identity, and each new identity begins at revision one.
	for _, c := range request.changes {
		if c.To != nil && renameKey(c.From) == renameKey(*c.To) {
			continue
		}
		from := c.From
		result, err := tx.Exec(`DELETE FROM doc WHERE kind=? AND scope=? AND name=? AND resource_version=?`, from.Kind, from.Scope, from.Name, from.ResourceVersion)
		if err != nil {
			return err
		}
		if affected, err := result.RowsAffected(); err != nil || affected != 1 {
			return fmt.Errorf("repository: 更名源已变化: %s", renameKey(from))
		}
	}
	for _, c := range request.changes {
		if c.To == nil {
			continue
		}
		to := c.To
		oldKey := renameKey(c.From)
		rv := stored[oldKey].rv + 1
		if oldKey != renameKey(*to) {
			rv = 1
		}
		content, err := renamedContent(to, rv)
		if err != nil {
			return err
		}
		if oldKey == renameKey(*to) {
			var result sql.Result
			result, err = tx.Exec(`UPDATE doc SET content=?, resource_version=?, updated_at=? WHERE kind=? AND scope=? AND name=? AND resource_version=?`,
				string(content), rv, stampNow(), to.Kind, to.Scope, to.Name, stored[oldKey].rv)
			if err == nil {
				if affected, rowErr := result.RowsAffected(); rowErr != nil || affected != 1 {
					err = fmt.Errorf("repository: 更名引用源已变化: %s", oldKey)
				}
			}
		} else {
			_, err = tx.Exec(`INSERT INTO doc (kind,scope,name,content,resource_version,updated_at) VALUES (?,?,?,?,?,?)`,
				to.Kind, to.Scope, to.Name, string(content), rv, stampNow())
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO doc_history (kind,scope,name,rev,content,applied_at,field_manager) VALUES (?,?,?,?,?,?,?)`,
			to.Kind, to.Scope, to.Name, rv, string(content), stampNow(), req.fm); err != nil {
			return err
		}
	}
	if err := checkRenamedSQL(tx, request.old); err != nil {
		return err
	}
	receiptContent, err := renamedContent(&rec, 1)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO doc (kind,scope,name,content,resource_version,updated_at) VALUES (?,?,?,?,?,?)`, rec.Kind, rec.Scope, rec.Name, string(receiptContent), 1, stampNow()); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO doc_history (kind,scope,name,rev,content,applied_at,field_manager) VALUES (?,?,?,?,?,?,?)`, rec.Kind, rec.Scope, rec.Name, 1, string(receiptContent), stampNow(), req.fm); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, c := range request.changes {
		r.opts.committed(Object{Kind: c.From.Kind, Scope: c.From.Scope, Name: c.From.Name})
		r.logApply(&c.From, stored[renameKey(c.From)].rv, "renamed", req)
		if c.To != nil {
			r.opts.committed(*c.To)
		}
	}
	r.opts.committed(rec)
	r.broadcast("rename:" + request.old + ":" + request.next)
	return nil
}

func checkRenamedRow(old, kind, scope, name, content string) error {
	if sysref.Historical(kind) {
		return nil
	}
	if scope == old || strings.HasPrefix(scope, old+"/") || kind == schemelib.KindServiceDesc && name == old || kind == schemelib.KindScope && name == old {
		return fmt.Errorf("repository: 更名后仍有旧系统对象: %s/%s/%s", kind, scope, name)
	}
	fields, err := sysref.Fields([]byte(content))
	if err != nil {
		return fmt.Errorf("repository: 更名后无法解析 %s/%s/%s 的声明引用", kind, scope, name)
	}
	for _, link := range sysref.Links(kind, scope, fields) {
		parts := strings.Split(link.To, "/")
		if len(parts) >= 3 && (parts[1] == old || parts[0] == schemelib.KindScope && parts[2] == old) {
			return fmt.Errorf("repository: 更名后仍有旧系统引用: %s/%s/%s %s", kind, scope, name, link.Field)
		}
	}
	stale, err := sysref.StaleRenameDeclarations([]byte(content), old)
	if err != nil {
		return fmt.Errorf("repository: 更名后无法核查 %s/%s/%s 的结构化引用: %w", kind, scope, name, err)
	}
	if len(stale) > 0 {
		return fmt.Errorf("repository: 更名后仍有旧系统声明引用: %s/%s/%s %s", kind, scope, name, stale[0])
	}
	return nil
}

func checkRenamedSQL(tx interface {
	Query(string, ...any) (*sql.Rows, error)
}, old string) error {
	rows, err := tx.Query(`SELECT kind,scope,name,content FROM doc`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, scope, name, content string
		if err := rows.Scan(&kind, &scope, &name, &content); err != nil {
			return err
		}
		if err := checkRenamedRow(old, kind, scope, name, content); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (r *SQLiteRepo) mongoRename(req *writeReq, sources map[string]bool) error {
	m := r.mongo
	request := req.rename
	ctx := context.WithoutCancel(req.ctx)
	var stored map[string]mongoDoc
	err := m.transaction(ctx, "doc_history", func(ctx context.Context, sequence int64) error {
		stored = map[string]mongoDoc{}
		var cfg sessionRow
		if err := m.Collection("session_config").FindOne(ctx, bson.M{"id": int64(1)}).Decode(&cfg); err == nil {
			if err := renameSessionConfigRow(cfg, request.old); err != nil {
				return err
			}
		} else if !errors.Is(err, mongo.ErrNoDocuments) {
			return fmt.Errorf("repository: 无法核查会话方案: %w", err)
		}
		rec := request.receipt
		if _, err := m.current(ctx, docKey(rec.Kind, rec.Scope, rec.Name)); err == nil {
			return fmt.Errorf("repository: 更名回执已存在: %s", renameKey(rec))
		} else if !errors.Is(err, ErrNotFound) {
			return err
		}
		count, err := m.Collection("doc_history").CountDocuments(ctx, docKey(rec.Kind, rec.Scope, rec.Name))
		if err != nil {
			return err
		}
		if count != 0 {
			return fmt.Errorf("repository: 更名回执有历史记录: %s", renameKey(rec))
		}
		for _, c := range request.changes {
			from := c.From
			row, err := m.current(ctx, docKey(from.Kind, from.Scope, from.Name))
			if err != nil {
				return err
			}
			if row.RV != from.ResourceVersion {
				return &ConflictError{Kind: from.Kind, Scope: from.Scope, Name: from.Name, Expected: from.ResourceVersion, Current: row.RV}
			}
			if row.Content != string(from.Content) {
				return fmt.Errorf("repository: 更名源正文已变化: %s", renameKey(from))
			}
			stored[renameKey(from)] = row
			if c.To != nil && renameKey(from) != renameKey(*c.To) {
				to := c.To
				_, err := m.current(ctx, docKey(to.Kind, to.Scope, to.Name))
				if err == nil && !sources[renameKey(*to)] {
					return fmt.Errorf("repository: 更名目标已存在: %s", renameKey(*to))
				}
				if err != nil && !errors.Is(err, ErrNotFound) {
					return err
				}
				var count int64
				count, err = m.Collection("doc_history").CountDocuments(ctx, docKey(to.Kind, to.Scope, to.Name))
				if err != nil {
					return err
				}
				if count != 0 {
					return fmt.Errorf("repository: 更名目标有历史记录: %s", renameKey(*to))
				}
			}
		}
		for _, c := range request.changes {
			if c.To != nil && renameKey(c.From) == renameKey(*c.To) {
				continue
			}
			from := c.From
			if _, err := m.Collection("doc").DeleteOne(ctx, docKey(from.Kind, from.Scope, from.Name)); err != nil {
				return err
			}
		}
		for _, c := range request.changes {
			if c.To == nil {
				continue
			}
			to := c.To
			rv := stored[renameKey(c.From)].RV + 1
			if renameKey(c.From) != renameKey(*to) {
				rv = 1
			}
			content, err := renamedContent(to, rv)
			if err != nil {
				return err
			}
			if err := m.save(ctx, to, rv, sequence, content, req.fm); err != nil {
				return err
			}
		}
		if err := m.eachDoc(ctx, bson.M{}, options.Find(), func(row mongoDoc) error {
			return checkRenamedRow(request.old, row.Kind, row.Scope, row.Name, row.Content)
		}); err != nil {
			return err
		}
		content, err := renamedContent(&rec, 1)
		if err != nil {
			return err
		}
		return m.save(ctx, &rec, 1, sequence, content, req.fm)
	})
	if err != nil {
		return err
	}
	for _, c := range request.changes {
		r.opts.committed(Object{Kind: c.From.Kind, Scope: c.From.Scope, Name: c.From.Name})
		r.logApply(&c.From, stored[renameKey(c.From)].RV, "renamed", req)
		if c.To != nil {
			r.opts.committed(*c.To)
		}
	}
	r.opts.committed(request.receipt)
	r.broadcast("rename:" + request.old + ":" + request.next)
	return nil
}

var _ SystemRenamer = (*SQLiteRepo)(nil)
