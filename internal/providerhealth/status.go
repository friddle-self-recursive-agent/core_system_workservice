// Package providerhealth keeps runtime observations separate from editable
// declarations. A healthy binding alone is not a successful service probe.
package providerhealth

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// TTL 是一次 ok 观察的有效期，超过后读取为 expired，直到有新的成功记录。
const TTL = 24 * time.Hour

type Observation struct {
	TestID string `json:"testId,omitempty"`
	Actor  string `json:"actor,omitempty"`
	Agent  string `json:"agent,omitempty"`

	Status    string    `json:"status"`
	Reason    string    `json:"reason"`
	CheckedAt time.Time `json:"checkedAt"`
	Revision  int64     `json:"revision"`
}
type Registry struct {
	mu       sync.Mutex
	onChange func(string, Observation)
	dir      string
	cache    map[string]Observation
}

var Current Registry

func (r *Registry) Open(dir string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if dir != "" {
		if e := os.MkdirAll(dir, 0700); e != nil {
			return e
		}
	}
	r.dir = dir
	r.cache = make(map[string]Observation)
	return nil
}
func (r *Registry) path(ref string) string {
	return filepath.Join(r.dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(ref))))
}
func (r *Registry) Record(ref string, rev int64, reason string) error {
	return r.RecordAs(ref, rev, reason, "", "")
}

// RecordAs attaches only authenticated actor and binding references, never model output.
func (r *Registry) RecordAs(ref string, rev int64, reason, actor, agent string) error {
	return r.RecordIfCurrent(ref, rev, reason, actor, agent, "", nil)
}

var ErrObservationChanged = errors.New("provider observation changed")

// RecordIfCurrent serializes the version check with writes from regular calls.
func (r *Registry) RecordIfCurrent(ref string, rev int64, reason, actor, agent, testID string, expected *time.Time) error {
	r.mu.Lock()
	old := r.cache[ref]
	if r.dir != "" {
		if b, err := os.ReadFile(r.path(ref)); err == nil {
			var disk Observation
			if json.Unmarshal(b, &disk) == nil && disk.CheckedAt.After(old.CheckedAt) {
				old = disk
			}
		}
	}
	if expected != nil && ((old.Revision == rev && !old.CheckedAt.Equal(*expected)) || old.Revision > rev) {
		r.mu.Unlock()
		return ErrObservationChanged
	}
	fn := r.onChange
	obs := Observation{TestID: testID, Actor: actor, Agent: agent, Status: "broken", Reason: reason, Revision: rev, CheckedAt: time.Now().UTC()}
	switch reason {
	case "manual-ok", "model-confirmed", "ready", "binding-checked", "ssh-reachable", "authorized-and-verified", "call-succeeded", "read-write-verified":
		obs.Status = "ok"
	case "quota-exhausted", "rate-limited", "manual-broken", "model-gateway", "model-timeout", "model-invalid-response", "not-ready", "missing-credential", "probe-failed", "disabled", "call-failed", "authorization-required", "missing-binding":
	default:
		obs.Reason = "probe-failed"
	}
	if r.cache == nil {
		r.cache = map[string]Observation{}
	}
	committed := false
	defer func() {
		if committed {
			r.cache[ref] = obs
		}
		r.mu.Unlock()
		if committed && fn != nil && ((old.CheckedAt.IsZero() && obs.Status == "broken") || (!old.CheckedAt.IsZero() && old.Status != obs.Status)) {
			fn(ref, obs)
		}
	}()
	if r.dir == "" {
		committed = true
		return nil
	}
	b, _ := json.Marshal(obs)
	f, e := os.CreateTemp(r.dir, ".probe-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	e = os.Rename(f.Name(), r.path(ref))
	committed = e == nil
	return e
}
func (r *Registry) Read(ref string, rev int64) Observation {
	r.mu.Lock()
	defer r.mu.Unlock()
	v := r.cache[ref]
	if r.dir != "" {
		var disk Observation
		if b, e := os.ReadFile(r.path(ref)); e == nil && json.Unmarshal(b, &disk) == nil && disk.CheckedAt.After(v.CheckedAt) {
			v = disk
		}
	}
	if v.Revision != rev || v.CheckedAt.IsZero() {
		return Observation{Status: "broken", Reason: "unchecked", Revision: rev}
	}
	if v.Status == "ok" && (time.Since(v.CheckedAt) > TTL || v.CheckedAt.After(time.Now().Add(time.Minute))) {
		v.Status = "broken"
		v.Reason = "expired"
	}
	return v
}

// OnTransition installs the lifecycle sink. Repeated identical health
// observations update the timestamp without producing duplicate changes.
func (r *Registry) OnTransition(fn func(string, Observation)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onChange = fn
}
