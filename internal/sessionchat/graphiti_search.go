package sessionchat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/graphiti"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
)

const ToolGraphSearch = "context.graph.search"

type graphSearch struct {
	Query      string     `json:"query"`
	Seeds      []string   `json:"seeds"`
	Candidates []string   `json:"candidates"`
	ValidAt    *time.Time `json:"validAt"`
	KnownAt    *time.Time `json:"knownAt"`
	Limit      int        `json:"limit"`
	MaxDepth   int        `json:"maxDepth"`
}
type graphItem struct {
	Ref      string              `json:"ref"`
	Hash     string              `json:"hash"`
	Relation string              `json:"relation"`
	Score    float64             `json:"score"`
	Why      string              `json:"why"`
	Evidence string              `json:"evidenceLocator"`
	Fact     *graphiti.Assertion `json:"fact,omitempty"`
	Path     []graphiti.Hop      `json:"path,omitempty"`
}
type graphResult struct {
	Communities []contextidx.Community `json:"communities,omitempty"`
	Added       int                    `json:"added"`
	Superseded  []string               `json:"superseded,omitempty"`
	QueryID     string                 `json:"queryID"`
	Projection  string                 `json:"projectionVersion"`
	ValidAt     time.Time              `json:"validAt"`
	KnownAt     time.Time              `json:"knownAt"`
	Degraded    bool                   `json:"degraded"`
	Items       []graphItem            `json:"items"`
	Remaining   int                    `json:"remainingChars"`
}

var errGraphInput = errors.New("需要有效的问题或起点、时间截面及方案允许的配额")
var errGraphUnavailable = errors.New("图谱索引或历史版本不可用，无法回放")
var errGraphDenied = errors.New("会话未启用该记忆查询")

func readGraphSearch(r io.Reader) (graphSearch, error) {
	var args graphSearch
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if d.Decode(&args) != nil || d.Decode(new(any)) != io.EOF {
		return args, errGraphInput
	}
	args.Query = strings.TrimSpace(args.Query)
	if len(args.Query) > 4096 || args.Query == "" && len(args.Seeds) == 0 || len(args.Seeds)+len(args.Candidates) > 50 || len(args.Candidates) > 0 && len(args.Seeds) == 0 || args.MaxDepth < 0 || args.MaxDepth > 2 || args.Limit < 0 || args.Limit > 50 {
		return args, errGraphInput
	}
	for _, list := range [][]string{args.Seeds, args.Candidates} {
		for _, ref := range list {
			if len(ref) > 512 || strings.Count(ref, "/") < 2 || strings.TrimSpace(ref) != ref {
				return args, errGraphInput
			}
		}
	}
	return args, nil
}

func (s *Service) searchMemory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	s.mu.Lock()
	sess := s.sessionForRequest(r)
	s.mu.Unlock()
	if sess == nil {
		http.NotFound(w, r)
		return
	}
	args, err := readGraphSearch(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	res, err := s.graphSearchFor(r, sess, args, nil)
	if err != nil {
		status := 403
		if err == errGraphInput {
			status = 400
		}
		if err == errGraphUnavailable {
			status = 503
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, res)
}

// toolBudget exists only for a live model turn. It is never accepted on the wire.
type graphTurnKey struct{}
type graphTurn struct {
	request   *http.Request
	ref       string
	remaining int
	seen      map[string]bool
	hashes    map[string]string
}

func (s *Service) graphSearchFor(r *http.Request, sess *Session, args graphSearch, turn *graphTurn) (graphResult, error) {
	var out graphResult
	ctx := r.Context()
	if !s.Schemes || s.Composer == nil || s.Index == nil {
		return out, errGraphUnavailable
	}
	s.mu.Lock()
	scope, ref := sess.Scope, sess.ChatSchemeRef
	sel := Selection{}
	if sess.Selection != nil {
		sel = *sess.Selection
	}
	sel.AgentRef = sess.AgentRef
	ok := s.sessions()[sess.ID] == sess && sessionVisible(r, sess) && sess.Creator != "" && sess.Creator == repository.DocumentActor(ctx) && sess.EditorRef == "" && sess.DocumentScope == ""
	s.mu.Unlock()
	if !ok {
		return out, errGraphDenied
	}
	if turn != nil {
		ref = turn.ref
	}
	p, err := sessionpolicy.Resolve(ctx, s.Objects, scope, ref, nil)
	if err != nil || !p.Memory.Uses(sessionpolicy.GraphitiSource) || !p.Memory.Uses("CtxCache") || slices.Contains(p.Rules.DeniedTools, ToolGraphSearch) || slices.Contains(p.Rules.DeniedTools, ToolContextFind) {
		return out, errGraphDenied
	}
	grants, err := s.Composer(r, sel, []string{})
	if err != nil {
		return out, errGraphDenied
	}
	if old := SearchGrants(ctx); old != nil {
		if grants.Allowed == nil {
			grants.Allowed = []string{}
			for k, v := range old {
				if v {
					grants.Allowed = append(grants.Allowed, k)
				}
			}
		} else {
			grants.Allowed = slices.DeleteFunc(slices.Clone(grants.Allowed), func(k string) bool { return !old[k] })
		}
	}
	m := p.Memory
	now := s.now().UTC()
	out.ValidAt, out.KnownAt = now, now
	if args.ValidAt != nil {
		out.ValidAt = *args.ValidAt
	}
	if args.KnownAt != nil {
		out.KnownAt = *args.KnownAt
	}
	if args.Limit == 0 {
		args.Limit = min(8, m.MaxDocs)
	}
	if args.Limit < 1 || args.Limit > m.MaxDocs || out.ValidAt.IsZero() || out.KnownAt.IsZero() || out.KnownAt.After(now) {
		return out, errGraphInput
	}
	var id [16]byte
	rand.Read(id[:])
	out.QueryID = hex.EncodeToString(id[:])
	out.Projection = "graphiti-go/v1"
	out.Items = []graphItem{}
	out.Remaining = m.MaxChars
	seen := map[string]bool{}
	hashes := map[string]string{}
	historical := args.ValidAt != nil || args.KnownAt != nil
	if turn != nil {
		out.Remaining = min(out.Remaining, turn.remaining)
		maps.Copy(seen, turn.seen)
		maps.Copy(hashes, turn.hashes)
	}
	add := func(it graphItem) {
		key := it.Ref + "\x00" + it.Hash
		if it.Fact != nil {
			key = fmt.Sprintf("%s@%d:%s:%d", it.Ref, it.Fact.Seq, it.Hash, it.Fact.Offset)
		} else if hashes[it.Ref] == it.Hash {
			return
		}
		if seen[key] || len(out.Items) >= args.Limit {
			return
		}
		raw, _ := json.Marshal(it)
		n := len([]rune(string(raw))) + 1
		if n > out.Remaining {
			out.Degraded = true
			return
		}
		seen[key] = true
		if it.Fact == nil && !historical {
			if h := hashes[it.Ref]; h != "" && h != it.Hash {
				out.Superseded = append(out.Superseded, it.Ref)
			}
			hashes[it.Ref] = it.Hash
		}
		out.Remaining -= n
		out.Items = append(out.Items, it)
	}
	var facts []graphItem
	if args.Query != "" {
		for _, f := range s.privateFacts(ctx, sess, p, grants.Allowed, args.Query, now, out.ValidAt, out.KnownAt, args.Limit) {
			facts = append(facts, graphItem{Ref: f.Ref, Hash: f.Hash, Relation: f.Predicate, Score: float64(f.Score), Why: "用户陈述，仅供核对", Evidence: fmt.Sprintf("event:%d@%d+%d", f.Seq, f.Offset, f.Length), Fact: &f})
		}
	}
	// Broad tag hits can fill every slot on a populated index. Give one
	// directly matching statement priority over inferred seeds. Explicit
	// seeds always go first. add still enforces the shared budget and dedup.
	if len(args.Seeds) == 0 && !historical {
		for _, item := range facts {
			if item.Score == 100 {
				add(item)
				if len(out.Items) != 0 {
					break
				}
			}
		}
	}
	version := s.Index.Version()
	q := graphiti.Query{ValidAt: out.ValidAt, KnownAt: out.KnownAt, Limit: args.Limit, MaxDepth: args.MaxDepth, Minimum: float64(m.MinRelevance)}
	scores := map[string]float64{}
	for _, seed := range args.Seeds {
		seed = canonicalSeed(seed)
		scores[seed] = 100
		q.Seeds = append(q.Seeds, graphiti.Seed{Ref: seed, Score: 100})
	}
	if len(q.Seeds) == 0 && !historical {
		pack, _, err := s.Index.GraphitiPack(ctx, contextidx.GraphRequest{Text: args.Query, Tags: contextidx.DeriveTags(args.Query), Grants: grants.Allowed, Now: now, Limit: args.Limit, Minimum: q.Minimum})
		if err != nil {
			return graphResult{}, errGraphUnavailable
		}
		for _, d := range pack.Chunks {
			key := d.Kind + "/" + d.Scope + "/" + d.Name
			scores[key] = d.Score
			q.Seeds = append(q.Seeds, graphiti.Seed{Ref: key, Score: d.Score})
		}
	}
	if len(q.Seeds) > 0 {
		src, _ := s.Objects.(contextidx.RevisionSource)
		for i, ref := range args.Candidates {
			args.Candidates[i] = canonicalSeed(ref)
		}
		snap, err := s.Index.GraphitiLookup(ctx, src, grants.Allowed, args.Candidates, q, historical, s.DesignTimeline)
		if err != nil {
			return graphResult{}, errGraphUnavailable
		}
		out.Degraded = out.Degraded || snap.Truncated
		for _, d := range snap.Sources {
			if score, ok := scores[d.Ref]; ok {
				locator := fmt.Sprintf("rev:%d", d.Version)
				if d.Blob != "" {
					locator = "git:" + d.Blob
				} else if d.Version < 1 {
					locator = "sha256:" + d.Hash
				}
				add(graphItem{Ref: d.Ref, Hash: d.Hash, Score: score, Relation: "seed", Why: "可见起点", Evidence: locator})
			}
		}
		for _, path := range snap.Paths {
			last := path.Hops[len(path.Hops)-1]
			hash := last.TargetHash
			if last.Reverse {
				hash = last.SourceHash
			}
			add(graphItem{Ref: path.Ref, Hash: hash, Path: path.Hops, Score: path.Score, Relation: last.Relation, Why: "授权范围内的版本关系", Evidence: "sha256:" + hash})
		}
	}
	for _, item := range facts {
		add(item)
	}
	if !historical {
		delivered := map[string]string{}
		for _, item := range out.Items {
			if item.Fact == nil {
				delivered[item.Ref] = item.Hash
			}
		}
		for _, topic := range s.Index.GraphitiCommunities(ctx, grants.Allowed, delivered) {
			raw, _ := json.Marshal(topic)
			cost := len([]rune(string(raw))) + 1
			if cost <= out.Remaining {
				out.Remaining -= cost
				out.Communities = append(out.Communities, topic)
			}
		}
	}
	if ctx.Err() != nil || version != s.Index.Version() {
		return graphResult{}, errGraphUnavailable
	}
	if turn != nil {
		turn.remaining = out.Remaining
		turn.seen = seen
		turn.hashes = hashes
	}
	out.Added = len(out.Items)
	return out, nil
}

func (s *Service) graphTool(ctx context.Context, sess *Session, raw string) (string, error) {
	t, _ := ctx.Value(graphTurnKey{}).(*graphTurn)
	if t == nil || len(raw) > 16<<10 {
		return "", errGraphDenied
	}
	args, err := readGraphSearch(strings.NewReader(raw))
	if err != nil {
		return "", err
	}
	res, err := s.graphSearchFor(t.request.WithContext(ctx), sess, args, t)
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(res)
	return string(body), err
}

func canonicalSeed(ref string) string {
	if tail, ok := strings.CutPrefix(ref, "DesignDoc/"); ok {
		return "Doc/design/" + tail
	}
	return ref
}
