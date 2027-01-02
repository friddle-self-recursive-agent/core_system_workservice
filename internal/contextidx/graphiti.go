package contextidx

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/graphiti"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func sourceHash(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Match only exact object keys and the existing design repository alias.
// Never fall back to a basename shared by several scopes.
func graphKey(ref string) string {
	if repo, path, ok := splitDesignInvolved(ref); ok {
		return docKey(schemelib.KindDoc, DesignDocScope(repo), DesignDocName(path))
	}
	return ref
}

func episode(d *Doc, at time.Time) graphiti.Episode {
	e := graphiti.Episode{Ref: d.Key(), Hash: d.sourceHash, Sequence: d.RV, ValidAt: at, RecordedAt: at}
	if d.RV > 0 {
		e.Revision = strconv.FormatInt(d.RV, 10)
	}
	typed := map[string]bool{}
	add := func(kind string, refs []TraceRef) {
		for _, r := range refs {
			target := graphKey(r.Doc)
			typed[target] = true
			rev := r.Rev
			if r.TargetRev != "" {
				if rev != "" && rev != r.TargetRev {
					continue
				}
				rev = r.TargetRev
			}
			// Missing revision is not an attestation of alignment.
			if rev != "" {
				e.Links = append(e.Links, graphiti.Link{Kind: kind, Target: target, TargetRev: rev})
			}
		}
	}
	add("implements", d.Trace.Implements)
	add("verifies", d.Trace.Verifies)
	for _, raw := range d.Related {
		// A stale typed edge must never reappear as an unversioned mention.
		if target := graphKey(raw); !typed[target] {
			e.Links = append(e.Links, graphiti.Link{Kind: "related", Target: target})
		}
	}
	return e
}

// The caller supplies the same grants as CtxCache. Worker pins are mandatory,
// even when the runtime's index has moved on to another version.
func graphVisible(ctx context.Context, d *Doc, restricted bool) bool {
	if d.sourceHash == "" || d.ReferenceOnly || d.Owner != "" || d.AccessScope != "" {
		return false
	}
	switch d.Kind {
	case "ChatSession", "Secret", schemelib.KindSessionLog, schemelib.KindProvider:
		return false
	}
	if d.Kind == schemelib.KindDoc && strings.HasPrefix(d.Scope, "design/") {
		return true
	}
	if repository.ScopedRuntimeObject(d.Kind, d.Scope) && repository.DocumentActor(ctx) != "" {
		return repository.DocumentAllowed(ctx, d.Scope, "read")
	}
	return restricted || d.Scope == "global" || repository.DocumentActor(ctx) != ""
}

type GraphRequest struct {
	Text                  string
	Tags, Grants, Favored []string
	Pins                  map[string]string // nil for Chat, exact raw hashes for a Worker
	Now                   time.Time
	Limit                 int
	Minimum               float64
}

// GraphitiPack returns a private pack. The shared cache contains neither
// relationships nor memory. A current index snapshot makes no statement about
// an earlier point in time. Historical queries use ReplayGraphiti.
func (ix *Index) GraphitiPack(ctx context.Context, r GraphRequest) (*Pack, []graphiti.Path, error) {
	if ix == nil || r.Now.IsZero() || r.Limit <= 0 || r.Limit > 50 {
		return nil, nil, errors.New("图谱索引或配额不可用")
	}
	allowed := grantKeys(r.Grants)
	pins := make(map[string]string, len(r.Pins))
	for ref, h := range r.Pins {
		pins[graphKey(ref)] = h
	}
	visible := map[string]bool{}
	ix.mu.RLock()
	version := ix.Version()
	for key, d := range ix.docs {
		if (r.Grants != nil && !allowed[key]) || (r.Pins != nil && pins[key] != d.sourceHash) || !graphVisible(ctx, d, r.Grants != nil) {
			continue
		}
		visible[key] = true
	}
	ix.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	favored := grantKeys(r.Favored)
	pack := assemble(ix, r.Tags, nil, nil, r.Limit, visible, favored)
	// A global scope bonus alone must not put an unrelated verification
	// document back into the prompt as a rule or concept anchor.
	anchor := func(c ChunkRef, kind string) bool {
		return strings.Contains(strings.ToLower(c.Kind+"/"+c.Name), kind) || strings.Contains(strings.ToLower(c.Title), kind)
	}
	pack.Rules = slices.DeleteFunc(pack.Rules, func(c ChunkRef) bool { return !anchor(c, "rule") })
	pack.Concepts = slices.DeleteFunc(pack.Concepts, func(c ChunkRef) bool { return !anchor(c, "concept") })
	// Use the normal relevance function and verified-reference bonus for
	// lexical seeds as well as tag hits. Do not mutate a cache entry.
	chunks := slices.Clone(pack.Chunks)
	if strings.TrimSpace(r.Text) != "" {
		chunks = append(chunks, hitRefs(ix, FindQuery{Q: r.Text, Tags: r.Tags, K: r.Limit, Allowed: visible, Favored: favored, RequireContentMatch: true}, r.Limit)...)
	}
	if ix.Version() != version {
		return nil, nil, errors.New("图谱装配期间索引已变化")
	}
	slices.SortStableFunc(chunks, func(a, b ChunkRef) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), strings.Compare(docKey(a.Kind, a.Scope, a.Name), docKey(b.Kind, b.Scope, b.Name)))
	})
	q := graphiti.Query{Allowed: visible, ValidAt: r.Now, KnownAt: r.Now, Minimum: r.Minimum, Limit: r.Limit}
	unique := map[string]bool{}
	pack.Chunks = nil
	for _, c := range chunks {
		key := docKey(c.Kind, c.Scope, c.Name)
		if unique[key] || !visible[key] || c.Score < r.Minimum {
			continue
		}
		unique[key] = true
		q.Seeds = append(q.Seeds, graphiti.Seed{Ref: key, Score: c.Score})
		pack.Chunks = append(pack.Chunks, c)
		if len(pack.Chunks) == r.Limit {
			break
		}
	}
	// Reserve at most one third of a full result set for graph discovery.
	// If no path qualifies the direct matches retain all their slots.
	seedCount := min(len(q.Seeds), r.Limit-r.Limit/3)
	q.Seeds = q.Seeds[:seedCount]
	q.Limit = r.Limit - seedCount
	var paths []graphiti.Path
	if seedCount > 0 && q.Limit > 0 {
		ix.mu.RLock()
		if ix.Version() != version {
			ix.mu.RUnlock()
			return nil, nil, errors.New("图谱装配期间索引已变化")
		}
		events := make([]graphiti.Episode, 0, len(visible))
		for ref := range visible {
			events = append(events, episode(ix.docs[ref], r.Now))
		}
		ix.mu.RUnlock()
		paths = graphiti.Expand(events, q)
		if len(paths) > 0 {
			via := map[string]bool{}
			for _, p := range paths {
				via[p.Ref] = true
			}
			pack.Chunks = slices.DeleteFunc(pack.Chunks, func(c ChunkRef) bool { return via[docKey(c.Kind, c.Scope, c.Name)] })
			pack.Chunks = pack.Chunks[:min(len(pack.Chunks), r.Limit-len(paths))]
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if ix.Version() != version {
		return nil, nil, errors.New("图谱装配期间索引已变化")
	}
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	if ix.Version() != version {
		return nil, nil, errors.New("图谱装配期间索引已变化")
	}
	pack.GraphHashes = map[string]string{}
	for _, group := range [][]ChunkRef{pack.Chunks, pack.Rules, pack.Concepts} {
		for _, c := range group {
			key := docKey(c.Kind, c.Scope, c.Name)
			if d := ix.docs[key]; d != nil && visible[key] {
				pack.GraphHashes[key] = d.sourceHash
			}
		}
	}
	for _, path := range paths {
		pack.GraphHashes[path.Ref] = ix.docs[path.Ref].sourceHash
	}
	pack.Degraded = len(pack.Chunks)+len(pack.Rules)+len(pack.Concepts) == 0
	pack.Prompt = buildPrompt(pack)
	return pack, paths, nil
}
