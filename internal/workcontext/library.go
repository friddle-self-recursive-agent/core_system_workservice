package workcontext

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sqlcompat"
)

// A view depends on a ref and a projection recipe. Cache entries are never
// authoritative: each use requires a fresh authorized source and matching hash.
type item struct {
	Recipe Slot
	Hash   string
	Value  views
	Check  string
}
type Record struct {
	Approval  *LessonReview     `json:"approval,omitempty"`
	Attempt   *AttemptRecord    `json:"attempt,omitempty"`
	Trace     []Read            `json:"trace,omitempty"`
	Selected  map[string]string `json:"selected,omitempty"`
	Event     string            `json:"event"`
	Run       int64             `json:"run"`
	Outcome   string            `json:"outcome"`
	Verified  bool              `json:"verified"`
	Hashes    map[string]string `json:"hashes"`
	Reads     []string          `json:"reads,omitempty"`
	Citations []string          `json:"citations,omitempty"`
	Repairs   []string          `json:"repairs,omitempty"`
	Proposals []string          `json:"proposals,omitempty"`
	Tags      []string          `json:"tags,omitempty"`
	Handoff   string            `json:"handoff,omitempty"`
}
type Library struct {
	mu      sync.Mutex
	db      *sqlcompat.DB
	mongo   *mongoLibrary
	entries map[string]item
	last    map[string]Record
	builds  uint64
	cleanup time.Time
	warn    func(error)
}

// New uses the host document database. A nil database is for transient backends.
func New(db *sqlcompat.DB, warn func(error)) (*Library, error) {
	l := &Library{db: db, entries: map[string]item{}, last: map[string]Record{}, warn: warn}
	if db == nil {
		return l, nil
	}
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS work_context_views (id CHAR(64) PRIMARY KEY, dep CHAR(64) NOT NULL, stamp BIGINT NOT NULL, payload TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS work_context_records (id CHAR(64) PRIMARY KEY, bucket CHAR(64) NOT NULL, stamp BIGINT NOT NULL, payload TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS work_context_dependencies ON work_context_views(dep)`,
		`CREATE INDEX IF NOT EXISTS work_context_history ON work_context_records(bucket,stamp)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			return nil, err
		}
	}
	return l, nil
}

func (l *Library) report(err error) {
	if err != nil && l.warn != nil {
		l.warn(err)
	}
}
func recipeID(s Slot) string { return ID([]any{"views-v1", s}) }
func (l *Library) get(s Slot) (v item) {
	key := recipeID(s)
	if l.mongo != nil {
		v, err := l.mongo.get(key)
		l.report(err)
		return v
	}
	if l.db == nil {
		return l.entries[key]
	}
	var raw string
	if l.db.QueryRow("SELECT payload FROM work_context_views WHERE id=?", key).Scan(&raw) == nil {
		_ = json.Unmarshal([]byte(raw), &v)
	}
	return
}
func (l *Library) put(s Slot, hash, body string) views {
	v := item{Recipe: s, Hash: hash, Value: project(s, body)}
	v.Check = ID([]any{v.Recipe, v.Hash, v.Value})
	key := recipeID(s)
	l.builds++
	if l.mongo != nil {
		l.report(l.mongo.put(key, s.Ref, v))
	} else if l.db == nil {
		if len(l.entries) >= 1024 {
			for k := range l.entries {
				delete(l.entries, k)
				break
			}
		}
		l.entries[key] = v
	} else {
		b, _ := json.Marshal(v)
		_, err := l.db.Exec("INSERT OR REPLACE INTO work_context_views(id,dep,stamp,payload) VALUES(?,?,?,?)", key, Hash(s.Ref), time.Now().UnixNano(), string(b))
		l.report(err)
	}
	return v.Value
}
func (l *Library) materialize(s Slot, src Source, body string, force bool) views {
	if l == nil {
		return project(s, body)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	hash := ID([]string{src.RawHash, Hash(body)})
	v := l.get(s)
	// A late completion cannot replace an event-refreshed revision.
	if force && (v.Hash == "" || v.Hash != hash) {
		return project(s, body)
	}
	if !force {
		if v.Recipe == s && v.Hash == hash && v.Check == ID([]any{s, hash, v.Value}) {
			return v.Value
		}
	}
	return l.put(s, hash, body)
}

// Refresh is invoked after a design commit. Empty source or a disappeared
// anchor removes the old view. Read-time checks also cover missed events.
func (l *Library) Refresh(ref string, src Source) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	affected := map[string]item{}
	if l.mongo != nil {
		if err := l.mongo.affected(ref, affected); err != nil {
			l.report(err)
			return
		}
	} else if l.db == nil {
		for k, v := range l.entries {
			if v.Recipe.Ref == ref {
				affected[k] = v
			}
		}
	} else {
		rows, err := l.db.Query("SELECT id,payload FROM work_context_views WHERE dep=?", Hash(ref))
		if err != nil {
			l.report(err)
			return
		}
		for rows.Next() {
			var k, raw string
			var v item
			if rows.Scan(&k, &raw) == nil && json.Unmarshal([]byte(raw), &v) == nil && v.Recipe.Ref == ref && recipeID(v.Recipe) == k {
				affected[k] = v
			}
		}
		l.report(rows.Err())
		rows.Close()
	}
	for k, v := range affected {
		body, err := Select(src.Body, v.Recipe.Selector)
		if err != nil || body == "" {
			if l.mongo != nil {
				l.report(l.mongo.remove(k))
			} else if l.db == nil {
				delete(l.entries, k)
			} else {
				_, err = l.db.Exec("DELETE FROM work_context_views WHERE id=?", k)
				l.report(err)
			}
			continue
		}
		hash := ID([]string{src.RawHash, Hash(body)})
		if hash != v.Hash || v.Check != ID([]any{v.Recipe, hash, v.Value}) {
			l.put(v.Recipe, hash, body)
		}
	}
}

func (l *Library) previous(key string, docs map[string]Source) (*Record, []string) {
	if l == nil || key == "" {
		return nil, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	var r Record
	if l.mongo != nil {
		if ok, err := l.mongo.previous(key, &r); !ok {
			l.report(err)
			return nil, nil
		}
	} else if l.db == nil {
		prev, ok := l.last[key]
		if !ok {
			return nil, nil
		}
		b, _ := json.Marshal(prev)
		_ = json.Unmarshal(b, &r)
	} else {
		var raw string
		err := l.db.QueryRow("SELECT payload FROM work_context_records WHERE bucket=? AND stamp>? ORDER BY stamp DESC LIMIT 1", Hash(key), time.Now().Add(-30*24*time.Hour).UnixNano()).Scan(&raw)
		if err != nil || json.Unmarshal([]byte(raw), &r) != nil {
			return nil, nil
		}
	}
	// Never echo an identifier or free-form handoff after a grant is removed.
	for ref := range r.Hashes {
		if _, ok := docs[ref]; !ok {
			return nil, []string{"scope changed"}
		}
	}
	var changed []string
	for ref, src := range docs {
		if r.Hashes[ref] != src.RawHash {
			changed = append(changed, ref)
		}
	}
	sort.Strings(changed)
	r.Trace = nil // Detailed read ranges stay in the audit record.
	if len(changed) > 0 {
		r.Handoff = ""
	}
	return &r, changed
}

// Complete rebuilds only reported cache errors from the pinned, sanitized
// source. A worker cannot supply replacement cache contents.
func (l *Library) Complete(p *Pack, r Record) error {
	if l == nil || p == nil {
		return nil
	}
	r.Trace = slices.Clone(p.Trace)
	r.Selected = p.Selected
	r.Hashes = map[string]string{}
	for ref, src := range p.Sources {
		r.Hashes[ref] = src.RawHash
	}
	restrict := func(refs []string) []string {
		out := []string{}
		for _, ref := range refs {
			if _, ok := p.Sources[ref]; ok && !slices.Contains(out, ref) {
				out = append(out, ref)
			}
		}
		return out
	}
	r.Reads, r.Citations, r.Repairs, r.Proposals = restrict(r.Reads), restrict(r.Citations), restrict(r.Repairs), restrict(r.Proposals)
	for _, s := range p.Slots {
		if slices.Contains(r.Repairs, s.Ref) {
			src := p.Sources[s.Ref]
			body, err := Select(src.Body, s.Selector)
			if err != nil {
				return err
			}
			l.materialize(s, src, body, true)
		}
	}
	if p.Key == "" {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.db == nil && l.mongo == nil {
		if prev, ok := l.last[p.Key]; ok && prev.Event == r.Event {
			return nil
		}
		if len(l.last) >= 1024 {
			for key := range l.last {
				delete(l.last, key)
				break
			}
		}
		raw, _ := json.Marshal(r)
		var snapshot Record
		_ = json.Unmarshal(raw, &snapshot)
		l.last[p.Key] = snapshot
		return nil
	}
	b, err := json.Marshal(r)
	if err != nil || len(b) > 60000 {
		return fmt.Errorf("invalid context record")
	}
	now := time.Now()
	if l.mongo != nil {
		err = l.mongo.complete(p.Key, r.Event, now, string(b))
	} else {
		_, err = l.db.Exec("INSERT INTO work_context_records(id,bucket,stamp,payload) VALUES(?,?,?,?) ON CONFLICT(id) DO NOTHING", ID([]string{p.Key, r.Event}), Hash(p.Key), now.UnixNano(), string(b))
	}
	if err == nil && now.After(l.cleanup) {
		l.cleanup = now.Add(time.Hour)
		cutoff := now.Add(-30 * 24 * time.Hour).UnixNano()
		for _, table := range []string{"work_context_records", "work_context_views"} {
			if l.mongo != nil {
				l.report(l.mongo.expire(table, cutoff))
				continue
			}
			_, gcErr := l.db.Exec("DELETE FROM "+table+" WHERE stamp<?", cutoff)
			l.report(gcErr)
		}
	}
	return err
}
