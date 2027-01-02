package contextidx

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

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
	snapshot, err := GraphitiHistory(ctx, src, q)
	return snapshot.Paths, err
}

type DesignTimeline interface {
	DesignVersionAt(context.Context, string, string, time.Time) ([]byte, string, time.Time, error)
}
type HistoricalRef struct {
	Blob      string    `json:"blob,omitempty"`
	Ref       string    `json:"ref"`
	Hash      string    `json:"hash"`
	Version   int64     `json:"version"`
	AppliedAt time.Time `json:"appliedAt"`
}
type HistorySnapshot struct {
	Truncated bool            `json:"truncated,omitempty"`
	Sources   []HistoricalRef `json:"sources"`
	Paths     []graphiti.Path `json:"paths"`
}

// GraphitiHistory never substitutes current content for a missing revision.
func GraphitiHistory(ctx context.Context, src RevisionSource, q graphiti.Query) (HistorySnapshot, error) {
	return replay(ctx, src, q, nil, nil, nil)
}

func replay(ctx context.Context, src RevisionSource, q graphiti.Query, visible map[string]bool, design DesignTimeline, owners map[string]string) (HistorySnapshot, error) {
	var out HistorySnapshot
	if src == nil && design == nil || q.ValidAt.IsZero() || q.KnownAt.IsZero() || len(q.Allowed) > 50 {
		return HistorySnapshot{}, errors.New("历史查询需要文档版本源、两个时间点及至多 50 个授权引用")
	}
	var events []graphiti.Episode
	var queue []string
	for ref, granted := range q.Allowed {
		if granted {
			queue = append(queue, ref)
		}
	}
	sort.Strings(queue)
	distances := map[string]int{}
	maxDepth := q.MaxDepth
	if maxDepth == 0 {
		maxDepth = 2
	}
	for i := 0; i < len(queue); i++ {
		ref := queue[i]
		if err := ctx.Err(); err != nil {
			return HistorySnapshot{}, err
		}
		var doc *Doc
		var at time.Time
		var rev int64
		var blob string
		if tail, isDesign := strings.CutPrefix(ref, "Doc/design/"); isDesign {
			repo, path, ok := strings.Cut(tail, "/")
			if !ok || design == nil {
				return HistorySnapshot{}, errors.New("设计版本源不可用")
			}
			cut := q.ValidAt
			if q.KnownAt.Before(cut) {
				cut = q.KnownAt
			}
			body, sha, when, err := design.DesignVersionAt(ctx, repo, path, cut)
			if err != nil {
				return HistorySnapshot{}, err
			}
			if body == nil {
				continue
			}
			if sha == "" || when.IsZero() || when.After(cut) {
				return HistorySnapshot{}, errors.New("设计版本不匹配")
			}
			doc = ParseDesignDoc(repo, path, body)
			if doc == nil || doc.Key() != ref || doc.System != owners[ref] {
				continue
			}
			at, blob = when, sha
		} else {
			if src == nil {
				return HistorySnapshot{}, errors.New("文档版本源不可用")
			}
			k, rest, ok := strings.Cut(ref, "/")
			sep := strings.LastIndexByte(rest, '/')
			if !ok || sep < 1 || sep == len(rest)-1 || graphKey(ref) != ref || strings.HasPrefix(ref, "Doc/design/") {
				return HistorySnapshot{}, errors.New("历史查询仅支持在册文档的精确引用")
			}
			s, n := rest[:sep], rest[sep+1:]
			current, err := src.Get(ctx, k, s, n)
			if errors.Is(err, repository.ErrNotFound) {
				continue
			}
			if err != nil {
				return HistorySnapshot{}, err
			}
			d := ParseDoc(current)
			if d == nil || d.Key() != ref || !graphVisible(ctx, d, true) {
				continue
			}
			rows, err := src.DocumentHistory(ctx, k, s, n)
			if err != nil {
				return HistorySnapshot{}, err
			}
			if len(rows) == 0 || int64(len(rows)) != current.ResourceVersion {
				return HistorySnapshot{}, errors.New("没有可复原的文档版本账")
			}
			var best repository.DocHistoryRow
			seen := map[int64]bool{}
			for _, row := range rows {
				if seen[row.Rev] || row.AppliedAt.IsZero() || row.Rev < 1 || row.Rev > current.ResourceVersion {
					return HistorySnapshot{}, errors.New("文档版本账不完整或已变化")
				}
				seen[row.Rev] = true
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
				return HistorySnapshot{}, err
			}
			doc = ParseDoc(&repository.Object{Kind: k, Scope: s, Name: n, ResourceVersion: best.Rev, Content: []byte(raw)})
			if doc == nil || doc.Key() != ref || best.Rev == current.ResourceVersion && doc.sourceHash != d.sourceHash {
				return HistorySnapshot{}, errors.New("历史文档解析失败")
			}
			at, rev = best.AppliedAt, best.Rev
		}
		if !graphVisible(ctx, doc, true) {
			continue
		}
		ev := episode(doc, at)
		if blob != "" {
			ev.Revision = blob
		}
		events = append(events, ev)
		for _, link := range ev.Links {
			if distances[ref] < maxDepth && visible[link.Target] && !q.Allowed[link.Target] {
				if len(queue) >= 50 {
					out.Truncated = true
					continue
				}
				distances[link.Target] = distances[ref] + 1
				queue = append(queue, link.Target)
				q.Allowed[link.Target] = true
			}
		}
		out.Sources = append(out.Sources, HistoricalRef{Ref: ref, Hash: doc.sourceHash, Version: rev, AppliedAt: at, Blob: blob})
	}
	sort.Slice(out.Sources, func(i, j int) bool { return out.Sources[i].Ref < out.Sources[j].Ref })
	out.Paths = graphiti.Expand(events, q)
	return out, nil
}

// GraphitiLookup intersects candidate names with the same current index grants
// used for prompt assembly. Only historical links discover further historical
// versions. Callers can nominate reverse candidates without granting access.
func (ix *Index) GraphitiLookup(ctx context.Context, src RevisionSource, grants []string, refs []string, q graphiti.Query, historical bool, design DesignTimeline) (HistorySnapshot, error) {
	if ix == nil || len(refs)+len(q.Seeds) > 50 {
		return HistorySnapshot{}, errors.New("索引或额度不可用")
	}
	allowed := grantKeys(grants)
	visible := map[string]bool{}
	owners := map[string]string{}
	q.Allowed = map[string]bool{}
	version := ix.Version()
	var events []graphiti.Episode
	var out HistorySnapshot
	ix.mu.RLock()
	for key, d := range ix.docs {
		if grants != nil && !allowed[key] || !graphVisible(ctx, d, grants != nil) {
			continue
		}
		if historical {
			visible[key] = true
			if strings.HasPrefix(key, "Doc/design/") {
				owners[key] = d.System
			}
			continue
		}
		q.Allowed[key] = true
		events = append(events, episode(d, q.ValidAt))
	}
	for _, seed := range q.Seeds {
		if historical {
			if visible[seed.Ref] {
				q.Allowed[seed.Ref] = true
			}
		} else if q.Allowed[seed.Ref] {
			d := ix.docs[seed.Ref]
			out.Sources = append(out.Sources, HistoricalRef{Ref: seed.Ref, Version: d.RV, Hash: d.sourceHash})
		}
	}
	ix.mu.RUnlock()
	if historical {
		if len(q.Allowed) == 0 {
			return out, nil
		}
		for _, ref := range refs {
			if visible[ref] {
				q.Allowed[ref] = true
			}
		}
		var err error
		out, err = replay(ctx, src, q, visible, design, owners)
		if err != nil {
			return HistorySnapshot{}, err
		}
	} else {
		out.Paths = graphiti.Expand(events, q)
	}
	if ix.Version() != version {
		return HistorySnapshot{}, errors.New("索引已变化")
	}
	return out, ctx.Err()
}
