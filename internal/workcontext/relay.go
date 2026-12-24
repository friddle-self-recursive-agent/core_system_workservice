package workcontext

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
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
		if q.URL.Path != Endpoint || q.Method != "POST" {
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
		if json.NewDecoder(http.MaxBytesReader(w, q.Body, 8192)).Decode(&req) != nil {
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
		case "self", "diff", "find":
			entries := []Entry{}
			for _, e := range p.Manifest {
				if !l.live(ctx, e.Ref) {
					http.Error(w, "context denied", 403)
					return
				}
				if req.Op != "find" || strings.Contains(strings.ToLower(e.Ref+" "+e.Selector+" "+e.Part+" "+p.References[e.Ref]), strings.ToLower(req.Ref)) {
					entries = append(entries, e)
				}
			}
			if req.Op == "diff" {
				out = map[string]any{"previous": p.Previous, "changed": p.Changes, "delta": p.Delta}
			} else {
				out = entries
			}
		case "expand":
			src, exists := p.Sources[req.Ref]
			if !exists || !l.live(ctx, req.Ref) {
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
