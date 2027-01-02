package apiserver

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Only references and display metadata are cached. A send always reads
// the selected keys from their current sources under the current principal.
type mentionSearch struct {
	adapters  map[string]mentionAdapter
	selectors map[string]string
	sources   []mentionAdapter
	d         *deps
	index     contextIdxFace
	mu        sync.Mutex
	cache     map[mentionKey]*mentionEntry
}
type mentionKey struct {
	subject     string
	kind        string
	permissions *permission.Snapshot
	scheme      uint64
	index       int64
}
type mentionEntry struct {
	expires time.Time
	items   []mention
}
type mention struct {
	recent     int64
	aliases    string
	priority   int
	preference int
	bySystem   bool
	indexed    bool
	shared     bool
	Kind       string   `json:"kind"`
	Scope      string   `json:"scope"`
	Name       string   `json:"name"`
	Title      string   `json:"title,omitempty"`
	System     string   `json:"system,omitempty"`
	Ref        string   `json:"ref"`
	Score      float64  `json:"score,omitempty"`
	Systems    []string `json:"-"`
}

func (m mention) in(s sessionchat.Selection) bool {
	return m.shared || s.System == "" || slices.Contains(m.Systems, s.System)
}
func (m mention) indexKey() string {
	return m.Kind + "/" + m.Scope + "/" + m.Name
}

type chatSubjectKey struct{}

// WithChatSubject supplies a verified non-HTTP principal to the shared
// composer. Identity is never taken from the text or model arguments.
func WithChatSubject(ctx context.Context, subject permission.Subject) context.Context {
	return context.WithValue(ctx, chatSubjectKey{}, subject)
}

func (ms *mentionSearch) access(r *http.Request) (context.Context, mentionKey) {
	sub := subjectFrom(r, nil)
	if principal, ok := r.Context().Value(chatSubjectKey{}).(permission.Subject); ok {
		sub = &principal
	}
	raw, _ := json.Marshal(sub)
	key := mentionKey{subject: string(raw), scheme: ms.d.sch.Generation()}
	if ix, ok := ms.index.(ctxIndexMetaFace); ok && w6ctxFaceUsable(ms.index) {
		key.index = ix.Version()
	}
	ctx := r.Context()
	if perm := ms.d.o.perm; perm != nil {
		key.permissions = perm.Snapshot()
		if authenticatedSubject(r) || ms.d.o.authRequired || sub.User != "" || len(sub.Roles)+len(sub.Groups) > 0 {
			// Match the cache key to the same immutable snapshot as the grant.
			v := ms.d.roleVisibility(ctx, key.permissions.ResolvedRoles(*sub))
			ctx = context.WithValue(ctx, visibilityKey{}, v)
		}
	}
	return ctx, key
}

func (ms *mentionSearch) catalog(ctx context.Context, key mentionKey) ([]mention, error) {
	now := time.Now()
	ms.mu.Lock()
	entry := ms.cache[key]
	ms.mu.Unlock()
	if entry != nil && now.Before(entry.expires) {
		return entry.items, nil
	}
	items, err := ms.list(ctx, key.kind)
	if err != nil {
		return nil, err
	}
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if ms.cache == nil || len(ms.cache) >= 32 {
		ms.cache = map[mentionKey]*mentionEntry{}
	}
	ms.cache[key] = &mentionEntry{expires: time.Now().Add(20 * time.Second), items: items}
	return items, nil
}

func (ms *mentionSearch) serve(w http.ResponseWriter, r *http.Request, view string) {
	w.Header().Set("Cache-Control", "private, no-store")
	ctx, key := ms.access(r)
	if v := visibility(ctx); v != nil && !v.allowRoute("/v1/chat/sessions") {
		writeJSON(w, 403, map[string]string{"error": "当前账号无对话权限"})
		return
	}
	if view == "composer" {
		f := readSystemFacets(ctx, ms.d.objects, ms.d.sch)
		systems := map[string]string{}
		for name, sys := range f.Systems {
			systems[name] = sys.Parent
		}
		choices := map[string][]mention{"agents": {}, "schemes": {}}
		for kind, bucket := range map[string]string{schemelib.KindAgent: "agents", schemelib.KindChatModeScheme: "schemes", schemelib.KindChatScheme: "schemes"} {
			if ms.d.objects != nil && ms.d.sch.ReadAdmitted(kind) {
				rows, err := listMetaOrList(ms.d.objects, ctx, kind, "")
				if err != nil {
					writeObjErr(w, err)
					return
				}
				for _, obj := range rows {
					if m, ok := ms.object(ctx, f, obj, nil); ok {
						choices[bucket] = append(choices[bucket], m)
					}
				}
			}
		}
		writeJSON(w, 200, map[string]any{"systems": systems, "agents": choices["agents"], "schemes": choices["schemes"]})
		return
	}
	q := r.URL.Query()
	sel := sessionchat.Selection{System: q.Get("system")}
	if ref := q.Get("ref"); ref != "" {
		// Recheck typed tokens and cached selections before offering an operation.
		view := &mentionView{ctx: ctx, f: readSystemFacets(ctx, ms.d.objects, ms.d.sch)}
		if len(ref) > 2048 {
			writeJSON(w, 400, map[string]string{"error": errMention.Error()})
			return
		}
		m, _, _ := ms.adapter(ref).read(view, ref)
		if m.Ref != ref || !m.in(sel) {
			writeJSON(w, 403, map[string]string{"error": errMention.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"count": 1, "hits": []mention{m}})
		return
	}
	query := strings.TrimSpace(q.Get("q"))
	key.kind, _ = ms.parseQuery(query)
	items, err := ms.catalog(ctx, key)
	if err != nil {
		writeJSON(w, 503, map[string]string{"error": "引用目录暂不可用"})
		return
	}
	k := min(50, max(1, atoiDefault(q.Get("k"), 12)))
	hits := ms.find(items, sel, query, k)
	writeJSON(w, 200, map[string]any{"count": len(hits), "hits": hits})
}

func (ms *mentionSearch) parseQuery(query string) (string, string) {
	term := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(query, "@")))
	const delimiters = "/:： \t　"
	head := term
	if i := strings.IndexAny(term, delimiters); i >= 0 {
		head = term[:i]
	}
	if kind := ms.selectors[head]; kind != "" {
		return kind, strings.Trim(term[len(head):], delimiters)
	}
	return "", strings.TrimSuffix(term, "/")
}

// Match the object identity only. A parent scope, a title or an indexed
// document mentioning this name must never stand in for the object.
func directScore(m mention, term string) float64 {
	name := strings.ToLower(m.Name)
	if strings.Contains(term, "/") {
		name = strings.ToLower(m.Scope) + "/" + name
	}
	switch {
	case term == "":
		return 1
	case term == name:
		return 106
	case strings.HasPrefix(name, term):
		return 103
	case strings.Contains(name, term):
		return 101
	}
	return 0
}

// Extend context/find with direct type and key lookup, including objects
// without indexed prose. Intersect permissions and scope before RAG ranking.
func (ms *mentionSearch) find(items []mention, sel sessionchat.Selection, query string, k int) []mention {
	direct, term := ms.parseQuery(query)
	words := strings.Fields(strings.ReplaceAll(term, "/", " "))
	hits := []mention{}
	allowed := map[string]bool{}
	byKey := map[string]mention{}
	for _, m := range items {
		if !m.in(sel) {
			continue
		}
		if direct != "" {
			if !strings.HasPrefix(m.Ref, direct+"/") {
				continue
			}
			if m.Score = directScore(m, term); m.Score > 0 {
				hits = append(hits, m)
			}
			continue
		}
		alias := m.aliases
		kind, name := strings.ToLower(m.Kind), strings.ToLower(m.Name)
		match := strings.ToLower(m.Ref + " " + m.Title + " " + m.System + " " + alias)
		all := true
		for _, word := range words {
			if !strings.Contains(match, word) {
				all = false
				break
			}
		}
		// Adapter-selected system names are first-class lookup keys. A
		// matching parent scope alone is weaker than the object itself.
		key := name
		if m.bySystem && m.System != "" {
			key = strings.ToLower(m.System)
		}
		switch {
		case term == "":
			m.Score = 1
		case strings.EqualFold(m.Ref, term):
			m.Score = 106
		case term == kind || slices.Contains(strings.Fields(alias), term):
			m.Score = 105
		case term == name || term == key:
			m.Score = 104
		case strings.HasPrefix(name, term) || strings.HasPrefix(kind, term) || strings.HasPrefix(key, term):
			m.Score = 103
		case all:
			m.Score = 101
		}
		if m.Score != 0 {
			hits = append(hits, m)
		} else if m.indexed {
			allowed[m.indexKey()] = true
			byKey[m.indexKey()] = m
		}
	}
	if term != "" && len(hits) < k && len(allowed) > 0 && w6ctxFaceUsable(ms.index) {
		for _, h := range ms.index.Find(contextidx.FindQuery{Q: query, K: k, Allowed: allowed, RequireContentMatch: true, PreferSystemMatch: true}) {
			if m, ok := byKey[h.Doc.Key()]; ok {
				m.Score = h.Score
				hits = append(hits, m)
			}
		}
	}
	slices.SortStableFunc(hits, func(a, b mention) int {
		if order := cmp.Or(
			cmp.Compare(b.Score, a.Score),
			cmp.Compare(b.priority, a.priority),
			cmp.Compare(b.preference, a.preference),
			cmp.Compare(b.recent, a.recent),
		); order != 0 {
			return order
		}
		if (a.System == "") != (b.System == "") {
			if a.System != "" {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Ref, b.Ref)
	})
	if len(hits) > 0 && (term == "" || hits[0].Score >= 103) {
		// Reserve a spot for each equally matched type before filling the
		// remaining slots. Even a large document tree cannot hide its system.
		seen := map[string]bool{}
		var rest []mention
		var first []mention
		for _, m := range hits {
			if m.Score == hits[0].Score && !seen[m.Kind] {
				seen[m.Kind] = true
				first = append(first, m)
			} else {
				rest = append(rest, m)
			}
		}
		hits = append(first, rest...)
	}
	return hits[:min(k, len(hits))]
}

var errMention = errors.New("引用、Agent 或范围不可用，请检查当前权限和所选系统后重新选择")
