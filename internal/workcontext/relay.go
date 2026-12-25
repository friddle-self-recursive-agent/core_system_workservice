package workcontext

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const Endpoint = "/v1/worker/context"

// Read describes delivered bytes, not proof that an agent reasoned about them.
type Read struct {
	Ref          string `json:"ref"`
	SelectorHash string `json:"selectorHash"`
	Offset       int    `json:"offset"`
	Bytes        int    `json:"bytes"`
}
type Request struct {
	Op       string `json:"op"`
	Ref      string `json:"ref,omitempty"`
	Selector string `json:"selector,omitempty"`
	Offset   int    `json:"offset,omitempty"`
}

// Hit keeps the manifest fields for existing find clients. Only the first
// matching passage is returned. Line numbers refer to the approved selection.
type Hit struct {
	Entry
	Line    int    `json:"line,omitempty"`
	Snippet string `json:"snippet,omitempty"`
}

// selectedSource is shared by discovery and expansion. A compressed view
// does not restrict recall, but the slot's selector and reviewed hash do.
func (p *Pack) selectedSource(e Entry) (Source, bool) {
	src, ok := p.Sources[e.Ref]
	if !ok || src.RawHash != e.Hash {
		return Source{}, false
	}
	text, err := Select(src.Body, e.Selector)
	if err != nil || (p.Selected[e.Ref] != "" && Hash(text) != p.Selected[e.Ref]) {
		return Source{}, false
	}
	src.Body = text
	return src, true
}

func matchSource(pattern *regexp.Regexp, e Entry, body, view string) (Hit, bool) {
	hit := Hit{Entry: e}
	loc := pattern.FindStringIndex(body)
	if loc == nil {
		return hit, pattern.MatchString(e.Ref + " " + e.Selector + " " + e.Part + " " + view)
	}
	hit.Line = 1 + strings.Count(body[:loc[0]], "\n")
	start, end := max(0, loc[0]-96), min(len(body), loc[1]+128)
	for start > 0 && !utf8.RuneStart(body[start]) {
		start++
	}
	for end < len(body) && !utf8.RuneStart(body[end]) {
		end--
	}
	hit.Snippet = body[start:end]
	return hit, true
}

type Expansion struct {
	Ref  string `json:"ref"`
	Hash string `json:"sha256"`
	Text string `json:"text"`
	Next int    `json:"next,omitempty"`
}
type Relay struct{ active sync.Map }
type lease struct {
	mu       sync.Mutex
	closed   bool
	until    time.Time
	live     func(context.Context, string) bool
	pack     *Pack
	reads    []string
	requests int
}

// Issue authorizes only the current attempt's sanitized snapshot. The token
// travels in the worker envelope, never in the prompt, URL, or run journal.
func (r *Relay) Issue(p *Pack, until time.Time, live func(context.Context, string) bool) (string, func() []string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", nil, err
	}
	token := hex.EncodeToString(b[:])
	l := &lease{pack: p, until: until, live: live}
	r.active.Store(token, l)
	return token, func() []string {
		r.active.Delete(token)
		l.mu.Lock()
		defer l.mu.Unlock()
		l.closed = true
		return slices.Clone(l.reads)
	}, nil
}

func (r *Relay) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path != Endpoint || (q.Method != http.MethodPost && q.Method != http.MethodGet) {
			next.ServeHTTP(w, q)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		token, ok := strings.CutPrefix(q.Header.Get("Authorization"), "Bearer ")
		v, found := r.active.Load(token)
		if !ok || !found {
			http.Error(w, "context denied", 403)
			return
		}
		ctx, cancel := context.WithTimeout(q.Context(), 10*time.Second)
		defer cancel()
		var req Request
		if q.Method == http.MethodGet {
			if len(q.URL.RawQuery) > 8192 {
				http.Error(w, "query too long", 400)
				return
			}
			args, err := url.ParseQuery(q.URL.RawQuery)
			if err != nil || args.Get("ref") == "" {
				http.Error(w, "invalid context reference", 400)
				return
			}
			for k, values := range args {
				if len(values) != 1 || (k != "ref" && k != "selector" && k != "offset") {
					http.Error(w, "invalid context parameter", 400)
					return
				}
			}
			req = Request{Op: "expand", Ref: args.Get("ref"), Selector: args.Get("selector")}
			if args.Has("offset") {
				req.Offset, err = strconv.Atoi(args.Get("offset"))
				if err != nil || req.Offset < 0 {
					http.Error(w, "invalid context offset", 400)
					return
				}
			}
		} else if json.NewDecoder(http.MaxBytesReader(w, q.Body, 8192)).Decode(&req) != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		l := v.(*lease)
		l.mu.Lock()
		defer l.mu.Unlock()
		l.requests++
		if l.closed || l.requests > 512 || time.Now().After(l.until) || !l.live(ctx, "") {
			http.Error(w, "context denied", 403)
			return
		}
		p := l.pack
		var out any
		switch req.Op {
		case "self", "diff", "find", "search":
			var pattern *regexp.Regexp
			hits := []Hit{}
			if req.Op == "find" || req.Op == "search" {
				term := strings.TrimSpace(req.Ref)
				if term == "" || len(term) > 512 {
					http.Error(w, "invalid search term", 400)
					return
				}
				pattern = regexp.MustCompile("(?i)" + regexp.QuoteMeta(term))
			}
			for _, e := range p.Manifest {
				if !l.live(ctx, e.Ref) {
					http.Error(w, "context denied", 403)
					return
				}
				if pattern != nil {
					src, valid := p.selectedSource(e)
					if !valid {
						http.Error(w, "context denied", 403)
						return
					}
					if hit, matched := matchSource(pattern, e, src.Body, p.References[e.Ref]); matched {
						hits = append(hits, hit)
					}
				}
			}
			if req.Op == "diff" {
				out = map[string]any{"previous": p.Previous, "changed": p.Changes, "delta": p.Delta}
			} else if pattern != nil {
				out = hits
			} else {
				out = p.Manifest
			}
		case "expand":
			idx := slices.IndexFunc(p.Manifest, func(e Entry) bool { return e.Ref == req.Ref })
			if idx < 0 || !l.live(ctx, req.Ref) {
				http.Error(w, "context denied", 403)
				return
			}
			src, ok := p.selectedSource(p.Manifest[idx])
			if !ok {
				http.Error(w, "context denied", 403)
				return
			}
			text, err := Select(src.Body, req.Selector)
			if err != nil || req.Offset < 0 || req.Offset >= len(text) || !utf8.RuneStart(text[req.Offset]) {
				http.Error(w, "invalid selector or offset", 400)
				return
			}
			end := min(req.Offset+64*1024, len(text))
			result := Expansion{Ref: req.Ref, Hash: src.RawHash}
			if end < len(text) {
				for !utf8.RuneStart(text[end]) {
					end--
				}
				result.Next = end
			}
			result.Text = text[req.Offset:end]
			out = result
		default:
			http.Error(w, "invalid context operation", 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(out); err == nil && req.Op == "expand" {
			if !slices.Contains(l.reads, req.Ref) {
				l.reads = append(l.reads, req.Ref)
			}
			if len(p.Trace) < 64 {
				p.Trace = append(p.Trace, Read{req.Ref, Hash(req.Selector), req.Offset, len(out.(Expansion).Text)})
			}
		}
	})
}
