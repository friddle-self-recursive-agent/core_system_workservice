// Package graphiti derives a time-specific view from immutable source versions.
// The caller owns storage, resolves identities and supplies current read grants.
// No model output or graph relation can create a grant.
package graphiti

import (
	"cmp"
	"math"
	"slices"
	"time"
)

// Episode is a complete replacement of one source's assertions at ValidAt.
// A correction to that point has a later RecordedAt or source sequence.
type Episode struct {
	Ref, Hash, Revision string
	ValidAt, RecordedAt time.Time
	Sequence            int64
	Removed             bool
	Links               []Link
}

type Link struct {
	Kind, Target, TargetRev string
}

type Query struct {
	ValidAt, KnownAt time.Time
	// Exact identities only. A missing grant, including a nil map, denies access.
	Allowed  map[string]bool
	Seeds    []Seed
	Limit    int
	Minimum  float64
	MaxDepth int
}

type Seed struct {
	Ref   string
	Score float64
}

type Hop struct {
	Source     string `json:"source"`
	SourceHash string `json:"sourceHash"`
	Relation   string `json:"relation"`
	Target     string `json:"target"`
	TargetHash string `json:"targetHash"`
	Reverse    bool   `json:"reverse,omitempty"`
}

type Path struct {
	Ref   string  `json:"ref"`
	Score float64 `json:"score"`
	Hops  []Hop   `json:"hops"`
}

func newer(a, b Episode) int {
	if c := a.ValidAt.Compare(b.ValidAt); c != 0 {
		return c
	}
	if c := a.RecordedAt.Compare(b.RecordedAt); c != 0 {
		return c
	}
	return cmp.Compare(a.Sequence, b.Sequence)
}

// Resolve uses the latest effective point that was already known. Do not close
// the old valid interval with a correction that was still unknown at KnownAt.
func resolve(events []Episode, q Query) map[string]Episode {
	best := make(map[string]Episode)
	conflict := make(map[string]bool)
	for _, e := range events {
		if e.Ref == "" || !q.Allowed[e.Ref] || e.ValidAt.IsZero() || e.RecordedAt.IsZero() ||
			e.ValidAt.After(q.ValidAt) || e.RecordedAt.After(q.KnownAt) {
			continue
		}
		old, ok := best[e.Ref]
		switch {
		case !ok || newer(e, old) > 0:
			best[e.Ref] = e
			delete(conflict, e.Ref)
		case newer(e, old) == 0 && (old.Hash != e.Hash || old.Revision != e.Revision || old.Removed != e.Removed || !slices.Equal(old.Links, e.Links)):
			conflict[e.Ref] = true
		}
	}
	for ref, e := range best {
		if e.Removed || e.Hash == "" || conflict[ref] {
			delete(best, ref)
		}
	}
	return best
}

func (h Hop) next() string {
	if h.Reverse {
		return h.Source
	}
	return h.Target
}

func compareHop(a, b Hop) int {
	return cmp.Or(cmp.Compare(a.next(), b.next()), cmp.Compare(a.Relation, b.Relation), cmp.Compare(a.Source, b.Source))
}

// Expand returns additional references only. A declared trace may be walked
// backwards to find an implementation or test. A plain mention is directional.
func Expand(events []Episode, q Query) []Path {
	if q.Limit <= 0 || len(q.Seeds) == 0 || len(q.Allowed) == 0 {
		return nil
	}
	active := resolve(events, q)
	adj := make(map[string][]Hop)
	for ref, e := range active {
		for _, l := range e.Links {
			target, ok := active[l.Target]
			if !ok || ref == l.Target || (l.TargetRev != "" && l.TargetRev != target.Revision && l.TargetRev != target.Hash) {
				continue
			}
			if l.Kind != "related" && l.TargetRev == "" {
				continue
			}
			if l.Kind != "implements" && l.Kind != "verifies" && l.Kind != "related" {
				continue
			}
			h := Hop{Source: ref, SourceHash: e.Hash, Relation: l.Kind, Target: l.Target, TargetHash: target.Hash}
			adj[ref] = append(adj[ref], h)
			if l.Kind != "related" {
				h.Reverse = true
				adj[l.Target] = append(adj[l.Target], h)
			}
		}
	}
	seeds := slices.Clone(q.Seeds)
	slices.SortFunc(seeds, func(a, b Seed) int { return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.Ref, b.Ref)) })
	seen := map[string]bool{}
	var frontier, found []Path
	limit := min(q.Limit, 50)
	for _, s := range seeds {
		if _, ok := active[s.Ref]; !ok || seen[s.Ref] || !(s.Score > 0 && s.Score <= 100) || s.Score < q.Minimum {
			continue
		}
		seen[s.Ref] = true
		frontier = append(frontier, Path{Ref: s.Ref, Score: s.Score})
		if len(frontier) == 50 {
			break
		}
	}
	for depth := 1; depth <= 2 && (q.MaxDepth == 0 || depth <= q.MaxDepth) && len(frontier) > 0; depth++ {
		var next []Path
		for _, p := range frontier {
			score := math.Round(p.Score*8.5) / 10
			if score < q.Minimum || score == 0 {
				continue
			}
			edges := adj[p.Ref]
			slices.SortFunc(edges, compareHop)
			edges = slices.Compact(edges)
			for _, h := range edges[:min(32, len(edges))] {
				key := h.next()
				if seen[key] {
					continue
				}
				seen[key] = true
				path := Path{Ref: key, Score: score, Hops: append(slices.Clone(p.Hops), h)}
				next = append(next, path)
				found = append(found, path)
				if len(found) >= limit {
					return found
				}
			}
		}
		frontier = next
	}
	return found
}
