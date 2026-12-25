// sqlite_search.go —— 正文命中检索（反向关联读面的文档 leg；零新表、零写路径）。
//
// 语义：在 doc.content 上做子串匹配（instr，字面量、非正则），返回命中对象 + 两份规模账：
// scanned=全库对象数（分母）、matched=命中总数（分子）。调用方据此如实呈现
// 「已扫 N 份 / 命中 M 份」——不把「没扫到」说成「没有」。
//
// 为什么不建索引：反向关联是低频读面（对象页/任务详情），全库 8000 行 6.7MB 的 instr
// 扫描实测 ~17ms；建 FTS/倒排要引入写路径与重建迁移，收益不抵成本（ref.md 规则 8
// 「只读投影、零写放大」同口径）。
package repository

import (
	"context"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// SearchContent 正文子串检索（limit<=0 时缺省 200；scanned=全库对象数，matched=命中总数）。
// needle 为空=零命中（不把空串当通配）。
func (r *SQLiteRepo) SearchContent(ctx context.Context, needle string, limit int) ([]*Object, int, int, map[string]int, error) {
	if needle == "" {
		return nil, 0, 0, nil, nil
	}
	if limit <= 0 {
		limit = 200
	}
	if r.mongo != nil {
		return r.mongo.search(ctx, needle, limit)
	}
	where, params, err := r.documentVisibility(ctx)
	if err != nil {
		return nil, 0, 0, nil, err
	}
	var scanned int
	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM doc WHERE `+where, params...).Scan(&scanned); err != nil {
		return nil, 0, 0, nil, fmt.Errorf("repository: 正文检索规模账: %w", err)
	}
	var matched int
	params = append(params, needle)
	// 按类型计数取全量命中（不随明细 limit 截断——「按类型：X 579」不能写成 200）。
	byKind := map[string]int{}
	kindRows, err := r.db.QueryContext(ctx,
		`SELECT kind, count(*) FROM doc WHERE `+where+` AND instr(content, ?) > 0 GROUP BY kind`, params...)
	if err != nil {
		return nil, 0, 0, nil, fmt.Errorf("repository: 正文命中分类: %w", err)
	}
	for kindRows.Next() {
		var k string
		var n int
		if err := kindRows.Scan(&k, &n); err != nil {
			kindRows.Close()
			return nil, 0, 0, nil, fmt.Errorf("repository: 正文命中分类读行: %w", err)
		}
		byKind[k] = n
		matched += n
	}
	kindRows.Close()
	if err := kindRows.Err(); err != nil {
		return nil, 0, 0, nil, fmt.Errorf("repository: 正文命中分类: %w", err)
	}
	if matched == 0 {
		return []*Object{}, scanned, 0, byKind, nil
	}

	rows, err := r.db.QueryContext(ctx,
		`SELECT kind, scope, name, resource_version, content FROM doc WHERE `+where+
			` AND instr(content, ?) > 0 ORDER BY kind, scope, name LIMIT ?`, append(params, limit)...)
	if err != nil {
		return nil, 0, 0, nil, fmt.Errorf("repository: 正文检索: %w", err)
	}
	defer rows.Close()
	out := make([]*Object, 0, limit)
	for rows.Next() {
		var o Object
		var raw string
		if err := rows.Scan(&o.Kind, &o.Scope, &o.Name, &o.ResourceVersion, &raw); err != nil {
			return nil, 0, 0, nil, fmt.Errorf("repository: 正文检索读行: %w", err)
		}
		o.Content = []byte(raw)
		out = append(out, &o)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, 0, nil, fmt.Errorf("repository: 正文检索遍历: %w", err)
	}
	return out, scanned, matched, byKind, nil
}

func (r *SQLiteRepo) documentVisibility(ctx context.Context) (string, []any, error) {
	ordinary := "(kind<>? AND (kind<>? OR scope IN ('global','builtin')))"
	args := []any{scheme.DocumentKind, schemelib.KindProvider}
	if DocumentActor(ctx) == "" {
		return ordinary, args, nil
	}
	rows, err := r.db.QueryContext(ctx, "SELECT DISTINCT scope FROM doc WHERE kind IN (?,?)", scheme.DocumentKind, schemelib.KindProvider)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var scope string
		if err := rows.Scan(&scope); err != nil {
			return "", nil, err
		}
		if DocumentAllowed(ctx, scope, "read") {
			args = append(args, scope)
		}
	}
	if err := rows.Err(); err != nil {
		return "", nil, err
	}
	if len(args) == 2 {
		return ordinary, args, nil
	}
	return "(" + ordinary + " OR scope IN (" + strings.TrimSuffix(strings.Repeat("?,", len(args)-2), ",") + "))", args, nil
}
