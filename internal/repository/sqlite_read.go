// sqlite_read.go —— SQLite 文档库读面/历史/watch（R-ENG-7 sqlite.go 行数收口纯搬家：
// Get/List/ListMeta/SeedFromLayout/History/RevContent/Watch/broadcast——零语义变化，
// 接收者同 *SQLiteRepo；写路径留在 sqlite.go。2026-11-29 拆分）。
package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// ─────────────────────────────────────────────────────────────────────────────
// 读路径：Get / List（语义与 git 后端一致：身份以文档内 metadata 为权威；只读面宽松）
// ─────────────────────────────────────────────────────────────────────────────

// Get 读取单个文档对象。
// #309 读面统一（存库现读兜底）：读路径只校验 scope 形——kind 注册闸属于写面（apply）；
// 行在即可读（scheme 陈旧缺 DocumentDiff/Task 等形态时判决文档/运行时记录照读），行不在
// 且形态未注册才给诚实 404（无此形态读面指引）。
func (r *SQLiteRepo) Get(ctx context.Context, kind, scope, name string) (*Object, error) {
	if !documentReadable(ctx, kind, scope) {
		return nil, ErrNotFound
	}
	if scope == "" {
		return nil, fmt.Errorf("%w: 写入/读取 %s 需显式 scope", ErrScope, kind)
	}
	if _, err := scopeDir(scope); err != nil {
		return nil, err
	}
	if r.mongo != nil {
		row, err := r.mongo.current(ctx, docKey(kind, scope, name))
		if err != nil {
			return nil, err
		}
		return docObject(kind, []byte(row.Content), scope, name)
	}
	var raw, storedKind, storedScope string
	err := r.db.QueryRow(`SELECT kind, scope, content FROM doc WHERE kind=? AND scope=? AND name=?`,
		kind, scope, name).Scan(&storedKind, &storedScope, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		if _, lerr := r.sch.Lookup(kind); lerr != nil {
			return nil, fmt.Errorf("%w: %s/%s/%s（kind %q 未注册且对象不在库——对象直读按存库现读，无此形态注册也无存库行）", ErrNotFound, kind, scope, name, kind)
		}
		return nil, fmt.Errorf("%w: %s/%s/%s", ErrNotFound, kind, scope, name)
	}
	if err != nil {
		return nil, fmt.Errorf("repository: docs DB 读取: %w", err)
	}
	if storedKind != kind || storedScope != scope || !documentReadable(ctx, storedKind, storedScope) {
		return nil, ErrNotFound
	}
	return docObject(kind, []byte(raw), scope, name)
}

// List 枚举对象：scope 给定则限定，scope="" 跨 scope 通配（该 kind 全部对象）。
// 实现注记（G-15 读侧高性能）：元数据直读 doc 表列（scope/name/resource_version）构造
// Object，不再逐行 splitDoc+YAML 解析——列=写路径身份闸门的权威投影（写入时 metadata.name/
// scope 与对象键强一致校验、resourceVersion 同轮反写正文；种子导入同闸），列直读与既有
// docObject 投影逐字段等价。Content 仍随行（Repository 接口契约：调度器/索引/导出等消费方
// 现读正文；列表瘦身面走 ListMeta——见下）。
func (r *SQLiteRepo) List(ctx context.Context, kind, scope string) ([]*Object, error) {
	if kind == scheme.DocumentKind && ctx.Value(documentAccessKey{}) == nil || scope != "" && !documentReadable(ctx, kind, scope) {
		return nil, nil
	}
	// #309 读面形态准入：kind 或 docType 注册命中皆可枚举（未注册=诚实 404）。
	if !r.sch.ReadAdmitted(kind) {
		return nil, fmt.Errorf("%w: scheme: kind %q not registered（读面准入=kind/docType 注册表）", ErrNotRegistered, kind)
	}
	if r.mongo != nil {
		return r.mongo.list(ctx, kind, scope, false)
	}
	var rows *sql.Rows
	var err error
	if scope == "" {
		rows, err = r.db.Query(`SELECT scope, name, resource_version, content FROM doc WHERE kind=? ORDER BY scope, name`, kind)
	} else {
		rows, err = r.db.Query(`SELECT scope, name, resource_version, content FROM doc WHERE kind=? AND scope=? ORDER BY name`, kind, scope)
	}
	if err != nil {
		return nil, fmt.Errorf("repository: docs DB 枚举: %w", err)
	}
	defer rows.Close()
	var out []*Object
	for rows.Next() {
		var o Object
		var raw string
		if err := rows.Scan(&o.Scope, &o.Name, &o.ResourceVersion, &raw); err != nil {
			return nil, fmt.Errorf("repository: docs DB 读行: %w", err)
		}
		if !documentReadable(ctx, kind, o.Scope) {
			continue
		}
		o.Kind = kind
		o.Content = []byte(raw)
		out = append(out, &o)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Scope != out[j].Scope {
			return out[i].Scope < out[j].Scope
		}
		return out[i].Name < out[j].Name
	})
	return out, rows.Err()
}

// ListMeta 元数据直读清单（G-15——列表投影面瘦身：SELECT 不取 content 列、零逐行 YAML
// 解析；正文仅单读路径 Get/RevContent 拉）。行集键/rv/排序与 List 同一（doc 表列权威投影，
// 见 List 实现注记）；Object.Content=nil——消费方（console 对象索引/关注报告/snapshot
// objects 桶等只需键与 rv 的读面）按需 Get 拉正文。
func (r *SQLiteRepo) ListMeta(ctx context.Context, kind, scope string) ([]*Object, error) {
	if kind == scheme.DocumentKind && ctx.Value(documentAccessKey{}) == nil || scope != "" && !documentReadable(ctx, kind, scope) {
		return nil, nil
	}
	// #309 读面形态准入：与 List 同口径（kind 或 docType 注册命中皆可枚举）。
	if !r.sch.ReadAdmitted(kind) {
		return nil, fmt.Errorf("%w: scheme: kind %q not registered（读面准入=kind/docType 注册表）", ErrNotRegistered, kind)
	}
	if r.mongo != nil {
		return r.mongo.list(ctx, kind, scope, true)
	}
	var rows *sql.Rows
	var err error
	if scope == "" {
		rows, err = r.db.Query(`SELECT scope, name, resource_version FROM doc WHERE kind=? ORDER BY scope, name`, kind)
	} else {
		rows, err = r.db.Query(`SELECT scope, name, resource_version FROM doc WHERE kind=? AND scope=? ORDER BY name`, kind, scope)
	}
	if err != nil {
		return nil, fmt.Errorf("repository: docs DB 元数据枚举: %w", err)
	}
	defer rows.Close()
	var out []*Object
	for rows.Next() {
		var o Object
		if err := rows.Scan(&o.Scope, &o.Name, &o.ResourceVersion); err != nil {
			return nil, fmt.Errorf("repository: docs DB 元数据读行: %w", err)
		}
		if !documentReadable(ctx, kind, o.Scope) {
			continue
		}
		o.Kind = kind
		out = append(out, &o)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Scope != out[j].Scope {
			return out[i].Scope < out[j].Scope
		}
		return out[i].Name < out[j].Name
	})
	return out, rows.Err()
}

// ListMetaPage bounds metadata reads with the primary key, independent of document size.
func (r *SQLiteRepo) ListMetaPage(ctx context.Context, kind, scope, search, afterScope, afterName string, limit int) ([]*Object, int, error) {
	if r.mongo != nil || kind == scheme.DocumentKind || kind == schemelib.KindProvider {
		return r.documentMetaPage(ctx, kind, scope, search, afterScope, afterName, limit)
	}
	if !r.sch.ReadAdmitted(kind) {
		return nil, 0, fmt.Errorf("%w: scheme: kind %q not registered", ErrNotRegistered, kind)
	}
	where := ` FROM doc WHERE kind=?`
	args := []any{kind}
	if scope != "" {
		where += ` AND scope=?`
		args = append(args, scope)
	}
	if search = strings.ToLower(strings.TrimSpace(search)); search != "" {
		where += ` AND (INSTR(LOWER(name), ?) > 0 OR INSTR(LOWER(scope), ?) > 0 OR INSTR(LOWER(kind), ?) > 0)`
		args = append(args, search, search, search)
	}
	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*)`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if afterScope != "" || afterName != "" {
		where += ` AND (scope>? OR (scope=? AND name>?))`
		args = append(args, afterScope, afterScope, afterName)
	}
	rows, err := r.db.QueryContext(ctx, `SELECT scope,name,resource_version`+where+` ORDER BY scope,name LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]*Object, 0, limit)
	for rows.Next() {
		o := &Object{Kind: kind}
		if err := rows.Scan(&o.Scope, &o.Name, &o.ResourceVersion); err != nil {
			return nil, 0, err
		}
		out = append(out, o)
	}
	return out, total, rows.Err()
}

// docObject 从存储原文投影 Object（身份以文档内 metadata 为权威；keyName 非空=读取请求键兜底）。
func docObject(kind string, raw []byte, scope, keyName string) (*Object, error) {
	doc, container, _, _, err := splitDoc(raw)
	if err != nil {
		return nil, err
	}
	_ = doc
	m, err := metaOf(container)
	if err != nil {
		return nil, err
	}
	objName := m.Name
	if objName == "" {
		objName = keyName
	}
	objScope := m.Scope
	if objScope == "" {
		objScope = scope
	}
	return &Object{Kind: kind, Name: objName, Scope: objScope, ResourceVersion: m.RV, Content: raw}, nil
}

// SeedFromLayout git 布局 → doc 表一次性种子导入（迁移路径：--docs 旧根 --docs-backend sqlite
// --docs-db 新库；空库才导入=幂等）。保留各对象 resourceVersion；布局里模板不可寻址/损坏的
// 文件跳过（与只读面宽松口径一致），返回导入行数。
func (r *SQLiteRepo) SeedFromLayout(root string) (int, error) {
	var n int
	if r.mongo != nil {
		count, err := r.mongo.count(context.Background())
		if err != nil {
			return 0, err
		}
		n = int(count)
	} else if err := r.db.QueryRow(`SELECT COUNT(*) FROM doc`).Scan(&n); err != nil {
		return 0, fmt.Errorf("repository: docs DB 计数: %w", err)
	}
	if n > 0 {
		return 0, nil // 非空库不导入（幂等——重复启动不重复灌）
	}
	inserted := 0
	for _, k := range r.sch.ListKinds() {
		objs, err := globObjects(root, r.sch, k.Name, "")
		if err != nil {
			continue // 该 kind 在布局下无可寻址分支（如 docType 单例文件）——跳过不致命
		}
		for _, o := range objs {
			if _, err := objectKeyValidation(r.sch, o.Kind, o.Scope, o.Name); err != nil {
				continue // 野对象/越界路径不导入（闸门口径与写路径一致）
			}
			if _, err := docObject(o.Kind, o.Content, o.Scope, o.Name); err != nil {
				continue // 损坏文件跳过
			}
			if r.mongo != nil {
				if err := r.mongo.seed(o); err != nil {
					return inserted, err
				}
				inserted++
				continue
			}
			if _, err := r.db.Exec(`INSERT INTO doc (kind, scope, name, content, resource_version, updated_at)
VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (kind, scope, name) DO NOTHING`,
				o.Kind, o.Scope, o.Name, string(o.Content), o.ResourceVersion, stampNow()); err != nil {
				return inserted, fmt.Errorf("repository: 种子导入 %s/%s/%s: %w", o.Kind, o.Scope, o.Name, err)
			}
			// issue #23 特殊写入路径记账：种子导入直接 INSERT doc（绕过 applyWrite），
			// 旧口径下逐次账零行=「导入对象无账」破口。补齐导入版本本身的一行账（rev=导入
			// rv、正文=布局原文逐字节、field_manager=seed:import 诚实标注导入来源）；导入前
			// 的历史版本正文布局未提供，不伪造——口径=导入对象逐次账自导入版本起算。
			if o.ResourceVersion > 0 {
				if _, err := r.db.Exec(`INSERT INTO doc_history
	(kind, scope, name, rev, content, applied_at, field_manager)
VALUES (?, ?, ?, ?, ?, ?, ?)`,
					o.Kind, o.Scope, o.Name, o.ResourceVersion, string(o.Content), stampNow(), "seed:import"); err != nil {
					return inserted, fmt.Errorf("repository: 种子历史入库 %s/%s/%s: %w", o.Kind, o.Scope, o.Name, err)
				}
			}
			inserted++
		}
	}
	return inserted, nil
}

// ─────────────────────────────────────────────────────────────────────────────
// 逐次正文历史读面（R-DOC-7 规则 4：doc_history=逐次账——周期 git 导出快照不得谎称；
// 读走连接池直连（G-15：文件库 WAL 读侧并行、写面串行队列单写者——读写互不阻塞））
// ─────────────────────────────────────────────────────────────────────────────

// DocHistoryRow 逐次历史行投影（不含正文——列表面瘦身；正文经 RevContent 读面）。
type DocHistoryRow struct {
	Rev          int64
	AppliedAt    time.Time
	FieldManager string
	Bytes        int // 该次正文字节长度（列表面容量观察，不携正文）
}

// History 满足 apiserver.DocHistoryFace（GET /v1/doc-history 清单读面）——语义同 DocHistory，
// 双名形态只为不改读面装配层契约（face 方法名 History，实现主名 DocHistory 保读面同源）。
func (r *SQLiteRepo) History(kind, scope, name string) ([]DocHistoryRow, error) {
	return r.DocHistory(kind, scope, name)
}

// DocHistory 对象逐次正文历史行集（rev 降序=最新翻页在前）。对象不在册（doc 与 history
// 双缺）→ ErrNotFound；issue #23 每版一行后新写对象恒有 rev1 起的行（含创建版），
// 空行集仅见于修复前遗留的在册老对象（无逐次账）——零历史=合法形态。
func (r *SQLiteRepo) DocHistory(kind, scope, name string) ([]DocHistoryRow, error) {
	return r.DocumentHistory(context.Background(), kind, scope, name)
}

func (r *SQLiteRepo) DocumentHistory(ctx context.Context, kind, scope, name string) ([]DocHistoryRow, error) {
	if !documentReadable(ctx, kind, scope) {
		return nil, ErrNotFound
	}
	if _, err := objectKeyValidation(r.sch, kind, scope, name); err != nil {
		return nil, err
	}
	if r.mongo != nil {
		return r.mongo.history(ctx, docKey(kind, scope, name))
	}
	rows, err := r.db.Query(`SELECT rev, applied_at, field_manager, LENGTH(CAST(content AS BLOB)) FROM doc_history
WHERE kind=? AND scope=? AND name=? ORDER BY rev DESC`, kind, scope, name)
	if err != nil {
		return nil, fmt.Errorf("repository: docs DB 历史查询: %w", err)
	}
	defer rows.Close()
	out := []DocHistoryRow{}
	for rows.Next() {
		var h DocHistoryRow
		var applied string
		if err := rows.Scan(&h.Rev, &applied, &h.FieldManager, &h.Bytes); err != nil {
			return nil, fmt.Errorf("repository: docs DB 历史读行: %w", err)
		}
		if t, perr := time.Parse(time.RFC3339Nano, applied); perr == nil {
			h.AppliedAt = t
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("repository: docs DB 历史枚举: %w", err)
	}
	if len(out) == 0 {
		// 零历史行：修复前遗留的在册老对象=合法零形态（新写路径每版一行，
		// 含创建版恒有行）；对象缺席=ErrNotFound。
		var n int
		if err := r.db.QueryRow(`SELECT COUNT(*) FROM doc WHERE kind=? AND scope=? AND name=?`,
			kind, scope, name).Scan(&n); err != nil {
			return nil, fmt.Errorf("repository: docs DB 计数: %w", err)
		}
		if n == 0 {
			return nil, fmt.Errorf("%w: %s/%s/%s", ErrNotFound, kind, scope, name)
		}
	}
	return out, nil
}

// RevContent 历史版本正文读面（RevContentFace 契约——GET /v1/rev-content 读半边；rv 由
// face 层验为正整数）。数据源=doc_history 逐次账（R-DOC-7 规则 4，issue #23 每版一行口径）：
// rv=现行 → doc 表现行正文（同 rv 的 history 行亦在册，现行命中优先读 doc 省一跳）；
// rv<现行 → doc_history 同 rev 行正文（该版入库原文逐字节）；其余 → ErrRevNotFound
// 读面零副作用零写路径。
func (r *SQLiteRepo) RevContent(ctx context.Context, kind, scope, name string, rv int64) (string, error) {
	if !documentReadable(ctx, kind, scope) {
		return "", ErrNotFound
	}
	if _, err := objectKeyValidation(r.sch, kind, scope, name); err != nil {
		return "", err
	}
	// 现行命中优先：现行正文即该 rv 时点正文（doc 表 resource_version 即该 rv）。
	if r.mongo != nil {
		return r.mongo.revision(ctx, docKey(kind, scope, name), rv)
	}
	var curRaw string
	var curRV int64
	err := r.db.QueryRow(`SELECT content, resource_version FROM doc WHERE kind=? AND scope=? AND name=?`,
		kind, scope, name).Scan(&curRaw, &curRV)
	switch {
	case err == nil && curRV == rv:
		return curRaw, nil
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return "", fmt.Errorf("repository: docs DB 读取: %w", err)
	}
	missingCurrent := errors.Is(err, sql.ErrNoRows)
	var raw string
	var got int64
	err = r.db.QueryRow(`SELECT content, rev FROM doc_history WHERE kind=? AND scope=? AND name=? AND rev=?`,
		kind, scope, name, rv).Scan(&raw, &got)
	if errors.Is(err, sql.ErrNoRows) {
		if missingCurrent {
			return "", fmt.Errorf("%w: %s/%s/%s", ErrNotFound, kind, scope, name)
		}
		return "", fmt.Errorf("%w: %s/%s/%s r%d",
			ErrRevNotFound, kind, scope, name, rv)
	}
	if err != nil {
		return "", fmt.Errorf("repository: docs DB 历史正文查询: %w", err)
	}
	return raw, nil
}

// Source face 形态标注（与 git 后端
// "git-backend" 分立：本面=doc_history 逐次账）。
func (r *SQLiteRepo) Source() string {
	if r.mongo != nil {
		return "mongodb-doc-history"
	}
	return "sqlite-doc-history"
}

// ─────────────────────────────────────────────────────────────────────────────
// Watch：进程内写直通知（单权威在库——无外部进程可改库，无需轮询兜底）
// ─────────────────────────────────────────────────────────────────────────────

// Watch 订阅库变更：先发当前代（对象数计数值），其后每次成功写发新代值。
// ctx 取消即关停（频道关闭）。语义与 GitRepo.Watch 对齐（首发现值 + 后续变更信号，
// 慢消费者丢旧保新——watch 是通知不是事件总线）。
func (r *SQLiteRepo) Watch(ctx context.Context) (<-chan string, error) {
	ch := make(chan string, 8)
	var init string
	if r.mongo != nil {
		count, _ := r.mongo.count(ctx)
		init = fmt.Sprint(count)
	} else if err := r.db.QueryRow(`SELECT COUNT(*) FROM doc`).Scan(&init); err != nil {
		init = "0"
	}
	r.mu.Lock()
	r.subs[ch] = struct{}{}
	r.mu.Unlock()
	go func() {
		defer func() {
			r.mu.Lock()
			delete(r.subs, ch)
			r.mu.Unlock()
			close(ch)
		}()
		sendNonBlock(ch, init)
		<-ctx.Done()
	}()
	return ch, nil
}

// broadcast 向全部订阅分发一次变更信号（非阻塞丢旧保新——与 sendChange 同口径，无 ctx 阻塞）。
func (r *SQLiteRepo) broadcast(v string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for ch := range r.subs {
		sendNonBlock(ch, v)
	}
}

func sendNonBlock(ch chan string, v string) {
	select {
	case ch <- v:
	default:
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- v:
		default:
		}
	}
}

// 编译期断言：SQLiteRepo 满足存储接口（Repository）。
var _ Repository = (*SQLiteRepo)(nil)
