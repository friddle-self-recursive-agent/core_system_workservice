package sessionpolicy

import (
	"context"
	"crypto/sha256"
	"fmt"

	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

// The partition deliberately excludes the runtime, model and workflow.
func (e Effective) Partition(scope, work, repo string) string {
	if scope == "" || work == "" || repo == "" || e.MemoryRef == "" {
		return ""
	}
	return fmt.Sprintf("memory/%x", sha256.Sum256([]byte(strings.Join([]string{scope, work, repo, e.MemoryRef}, "\x00"))))
}

type Usage struct {
	Reference string   `json:"ref,omitempty"`
	History   int      `json:"history"`
	Lessons   int      `json:"lessons"`
	Cache     string   `json:"cache,omitempty"`
	Sources   []string `json:"sources,omitempty"`
	Chars     int      `json:"chars"`
	Warning   string   `json:"warning,omitempty"`
}
type Ledger interface {
	MemoryRows(context.Context, string, int) ([]repository.SessionWriteback, error)
}

// History is already filtered for the authenticated session. Cache results are
// candidates only. Never inject the global pack or cached private memories.
func (e Effective) Recall(ctx context.Context, src Reader, ix *contextidx.Index, partition, query, history string, allowed []string, now time.Time) (string, Usage) {
	return e.recall(ctx, src, ix, partition, query, history, allowed, now, nil, nil, false)
}

// RecallWorker uses the index only for ranking. Its potentially newer brief
// must not bypass the approved version or a template's compression decision.
func (e Effective) RecallWorker(ctx context.Context, src Reader, ix *contextidx.Index, partition, query string, allowed, tags, favored []string, now time.Time) (string, Usage) {
	return e.recall(ctx, src, ix, partition, query, "", allowed, now, tags, favored, true)
}

func (e Effective) recall(ctx context.Context, src Reader, ix *contextidx.Index, partition, query, history string, allowed []string, now time.Time, tags, favored []string, pinned bool) (string, Usage) {
	m := e.Memory
	u := Usage{Reference: e.MemoryRef}
	if !m.Enabled {
		return "", u
	}
	var b strings.Builder
	add := func(text string) bool {
		if text == "" || u.Chars >= m.MaxChars {
			return false
		}
		chars := []rune(text + "\n")
		if len(chars) > m.MaxChars-u.Chars {
			chars = chars[:m.MaxChars-u.Chars]
		}
		b.WriteString(string(chars))
		u.Chars += len(chars)
		return true
	}
	if m.Uses("history") && m.HistoryTurns > 0 && add(history) {
		u.History = len([]rune(history))
		if u.History > u.Chars {
			u.History = u.Chars
		}
	}
	cutoff := now.Add(-time.Duration(m.TTLMinutes) * time.Minute)
	if m.Uses("session_writeback") && partition != "" && m.MaxLessons > 0 {
		if store, ok := src.(Ledger); ok {
			rows, err := store.MemoryRows(ctx, partition, m.MaxLessons)
			if err != nil {
				u.Warning = "经验记录暂不可用"
			}
			seen := map[string]bool{}
			for _, r := range rows {
				at, err := time.Parse(time.RFC3339Nano, r.At)
				if err != nil || at.Before(cutoff) || r.Resource != partition {
					continue
				}
				for _, lesson := range r.Lessons {
					if !seen[lesson] && u.Lessons < m.MaxLessons && add(lesson) {
						u.Lessons++
						seen[lesson] = true
					}
				}
			}
		} else {
			u.Warning = "未配置经验存储"
		}
	}
	if m.Uses("CtxCache") {
		u.Cache = "unavailable"
		if ix != nil {
			k := 8
			if m.Full() {
				if m.MaxDocs > 0 {
					k = m.MaxDocs
				}
				if k > 50 {
					k = 50
				}
			}
			queryTags := append(contextidx.DeriveTags(query), tags...)
			// allowed=nil = 不设限（FindQuery.Allowed 同语义）；显式白名单只承载
			// 比索引更窄的真实边界（空串/模式资料充数=零候选，不猜测放行）。
			var pack *contextidx.Pack
			if allowed == nil {
				pack = contextidx.AssembleUnrestricted(ix, queryTags, k, favored)
			} else {
				pack = contextidx.AssembleRanked(ix, queryTags, allowed, k, favored)
			}
			u.Cache = pack.CacheWhy
			if pack.GeneratedAt.Before(cutoff) {
				u.Cache = "expired"
			} else {
				seen := map[string]bool{}
				include := func(c contextidx.ChunkRef) {
					ref := c.Kind + "/" + c.Scope + "/" + c.Name
					line := ref + " " + c.Brief
					if pinned {
						line = ref
					}
					if !seen[ref] && add(line) {
						u.Sources = append(u.Sources, ref)
						seen[ref] = true
					}
				}
				for _, c := range pack.Chunks {
					if m.Full() && m.MinRelevance > 0 && c.Score < float64(m.MinRelevance) {
						continue
					}
					include(c)
				}
				if m.Full() {
					// Anchors are restricted to the same grant set.
					anchors := []contextidx.ChunkRef(nil)
					if m.InjectConcepts {
						anchors = append(anchors, pack.Concepts...)
					}
					if m.InjectRules {
						anchors = append(anchors, pack.Rules...)
					}
					for _, c := range anchors {
						include(c)
					}
				}
			}
		}
	}
	return b.String(), u
}
