package contextidx

import (
	"context"
	"errors"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/graphiti"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

// RevisionSource is provided by the docs repository, including its own
// document access checks. Design repository SHAs require a separate reader.
type RevisionSource interface {
	Get(context.Context, string, string, string) (*repository.Object, error)
	DocumentHistory(context.Context, string, string, string) ([]repository.DocHistoryRow, error)
	RevContent(context.Context, string, string, string, int64) (string, error)
}

// ReplayGraphiti is an internal read-only operation, deliberately separate
// from current prompt assembly. Allowed is a bounded set of exact refs, already
// authorized by the caller for historical reads. No grant is inferred from edges.
// For core document revisions the effective time is their apply time.
func ReplayGraphiti(ctx context.Context, src RevisionSource, q graphiti.Query) ([]graphiti.Path, error) {
	if src == nil || q.ValidAt.IsZero() || q.KnownAt.IsZero() || len(q.Allowed) > 50 {
		return nil, errors.New("历史查询需要文档版本源、两个时间点及至多 50 个授权引用")
	}
	var events []graphiti.Episode
	for ref, granted := range q.Allowed {
		if !granted {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		parts := strings.SplitN(ref, "/", 3)
		if len(parts) != 3 || graphKey(ref) != ref || strings.HasPrefix(ref, "Doc/design/") {
			return nil, errors.New("历史查询仅支持在册文档的精确引用")
		}
		k, s, n := parts[0], parts[1], parts[2]
		current, err := src.Get(ctx, k, s, n)
		if errors.Is(err, repository.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		d := ParseDoc(current)
		if d == nil || d.Key() != ref || !graphVisible(ctx, d, true) {
			continue
		}
		rows, err := src.DocumentHistory(ctx, k, s, n)
		if err != nil {
			return nil, err
		}
		var best repository.DocHistoryRow
		for _, row := range rows {
			if row.AppliedAt.IsZero() || row.Rev < 1 || row.Rev > current.ResourceVersion {
				return nil, errors.New("文档版本账不完整或已变化")
			}
			if row.AppliedAt.After(q.ValidAt) || row.AppliedAt.After(q.KnownAt) {
				continue
			}
			if row.AppliedAt.After(best.AppliedAt) || row.AppliedAt.Equal(best.AppliedAt) && row.Rev > best.Rev {
				best = row
			}
		}
		if best.Rev == 0 {
			continue
		}
		raw, err := src.RevContent(ctx, k, s, n, best.Rev)
		if err != nil {
			return nil, err
		}
		doc := ParseDoc(&repository.Object{Kind: k, Scope: s, Name: n, ResourceVersion: best.Rev, Content: []byte(raw)})
		if doc == nil {
			return nil, errors.New("历史文档解析失败")
		}
		events = append(events, episode(doc, best.AppliedAt))
	}
	return graphiti.Expand(events, q), nil
}
