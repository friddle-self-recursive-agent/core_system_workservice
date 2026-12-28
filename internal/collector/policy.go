// Package collector turns observations into actionable events before workflow dispatch.
package collector

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// LogSelector scopes a shared log table to one environment, before sampling.
type LogSelector struct {
	Column string   `json:"column"`
	Path   []string `json:"path"`
	Values []string `json:"values"`
}

var fieldName = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]{0,99}$")

func (s LogSelector) valid() bool {
	if !fieldName.MatchString(s.Column) || len(s.Path) == 0 || len(s.Path) > 8 || len(s.Values) == 0 || len(s.Values) > 512 {
		return false
	}
	for _, key := range s.Path {
		if !fieldName.MatchString(key) {
			return false
		}
	}
	for _, value := range s.Values {
		if !id.MatchString(value) {
			return false
		}
	}
	return true
}

// HTTPAccess reads structured access logs independently from application severity.
// Its fields and the source selector refer to the same JSON column.
type HTTPAccess struct {
	Service        string `json:"service"`
	NamespaceField string `json:"namespaceField"`
	StatusField    string `json:"statusField"`
	UpstreamField  string `json:"upstreamField"`
}

type LogTable struct {
	Services                                                       []string     `json:"services,omitempty"`
	Exclude                                                        []string     `json:"exclude,omitempty"`
	HTTP                                                           *HTTPAccess  `json:"http,omitempty"`
	Selector                                                       *LogSelector `json:"selector,omitempty"`
	Database, Table, Timestamp, Namespace, Service, Level, Message string
	Minutes, MaxRows                                               int
}
type Source struct {
	MinCount                                          int
	EvidenceMode                                      string
	LogTable                                          *LogTable
	Checks                                            []map[string]string
	Name, Provider, Ops, Environment, Operation, Mode string
	Namespaces                                        []string
}
type Lane struct{ Class, Event, Workflow string }

type Adapter struct {
	Source, Namespace, Service, Rule, Frame, Route, Workflow string
	MinCount, MaxAgeSeconds                                  int
	Steps                                                    map[string]json.RawMessage
}
type Policy struct {
	SystemRouting              bool
	Metrics                    MetricPolicy
	Agent, Involved, StateFile string
	Environments               map[string]Lane
	Adapters                   []Adapter
	Kind                       string
	Enabled                    bool
	IntervalSeconds            int
	Sources                    []Source
	Filter                     struct {
		DiagnosticRules []string
		CodeRules       []string
		OpsRules        []string
		Ignore          []string
		MinCount        int
	}
	Dedup struct {
		Key                             []string
		StreamQuietSeconds              map[string]int
		CooldownSeconds, QuietSeconds   int
		RetainHours                     int
		ReuseTicket, RequireNewEvidence bool
	}
}

// Decode validates the optional polling section of a runtime snapshot.
// Stream owners keep their own schedules and never enter the polling loop.
func Decode(raw map[string]any) (Policy, error) {
	var p Policy
	b, e := json.Marshal(raw)
	if e != nil {
		return p, e
	}
	if e = json.Unmarshal(b, &p); e != nil {
		return p, e
	}
	if !p.Enabled {
		return p, nil
	}
	if p.SystemRouting && len(p.Adapters) > 0 {
		return p, errors.New("choose either system routing or legacy adapters")
	}
	if p.Metrics.Enabled && (p.Metrics.RetentionDays < 1 || p.Metrics.RetentionDays > 90) {
		return p, errors.New("invalid Collector metric retention")
	}
	if p.Kind != "Collector" || p.IntervalSeconds < 30 || p.IntervalSeconds > 3600 || p.Filter.MinCount < 1 ||
		p.Dedup.QuietSeconds < 0 || p.Dedup.QuietSeconds > p.Dedup.RetainHours*3600 || p.Dedup.CooldownSeconds < 0 || p.Dedup.RetainHours < 1 || p.Dedup.RetainHours > 24*365 || p.Dedup.CooldownSeconds > p.Dedup.RetainHours*3600 ||
		!p.Dedup.ReuseTicket || !p.Dedup.RequireNewEvidence || !slices.Equal(p.Dedup.Key, []string{"environment", "namespace", "service", "rule", "frame"}) {
		return p, errors.New("invalid Collector filter or dedup policy")
	}
	for stream, seconds := range p.Dedup.StreamQuietSeconds {
		if !id.MatchString(stream) || p.Dedup.QuietSeconds <= 0 || seconds < p.Dedup.QuietSeconds || seconds > p.Dedup.RetainHours*3600 {
			return p, errors.New("invalid stream quiet period")
		}
	}
	if len(p.Sources) > 0 && (!filepath.IsAbs(p.StateFile) || filepath.Base(p.StateFile) != "collector.json" || p.Agent == "" || p.Involved == "") {
		return p, errors.New("Collector state, reader and involved are required")
	}
	seen := map[string]bool{}
	for _, src := range p.Sources {
		lane, ok := p.Environments[src.Environment]
		if !id.MatchString(src.Name) || seen[src.Name] || !ok || src.Connector() == "" || !id.MatchString(src.Operation) || !strings.HasPrefix(src.Provider, "Provider/") || !id.MatchString(src.Environment) {
			return p, errors.New("invalid Collector source or binding")
		}
		if src.EvidenceMode != "" && src.EvidenceMode != "metadata" && !(src.Mode == "stream" && lane.Class == "internal" && src.EvidenceMode == "full") {
			return p, errors.New("unsupported evidence mode")
		}
		if src.Mode == "stream" {
			if lane.Class != "internal" {
				return p, errors.New("stream requires internal role")
			}
		} else if (src.Mode != "active" && src.Mode != "sample") || lane.Class == "" || !id.MatchString(strings.ToLower(lane.Event)) || len(src.Namespaces) == 0 || !workflowRef.MatchString(lane.Workflow) || src.Operation != "inspect" {
			return p, errors.New("invalid Collector environment or read operation")
		}
		if src.LogTable != nil && src.LogTable.Selector != nil && !src.LogTable.Selector.valid() {
			return p, errors.New("invalid log selector")
		}
		if table := src.LogTable; table != nil {
			for _, svc := range table.Services {
				if !id.MatchString(svc) {
					return p, errors.New("invalid log service")
				}
			}
			for _, term := range table.Exclude {
				if len(term) == 0 || len(term) > 256 {
					return p, errors.New("invalid log exclusion")
				}
			}
			if len(table.Exclude) > 64 || len(table.Services) > 512 || (table.HTTP != nil && (len(table.Services) > 0 || len(table.Exclude) > 0)) {
				return p, errors.New("unsupported log filter")
			}
		}
		if src.MinCount < 0 {
			return p, errors.New("invalid source threshold")
		}
		if src.LogTable != nil && src.LogTable.HTTP != nil {
			a := src.LogTable.HTTP
			if src.Mode != "sample" || src.LogTable.Selector == nil || !id.MatchString(a.Service) || !fieldName.MatchString(a.NamespaceField) || !fieldName.MatchString(a.StatusField) || !fieldName.MatchString(a.UpstreamField) {
				return p, errors.New("invalid HTTP log mapping")
			}
		}
		for _, ns := range src.Namespaces {
			if !id.MatchString(ns) {
				return p, errors.New("invalid namespace")
			}
		}
		seen[src.Name] = true
	}
	for _, a := range p.Adapters {
		if a.Frame != "" {
			if _, err := regexp.Compile(a.Frame); err != nil {
				return p, errors.New("invalid collector frame filter")
			}
		}
	}
	return p, nil
}

func (s Source) Connector() string {
	ref := strings.Split(s.Ops, "/")
	if len(ref) != 3 || ref[0] != "ConnectorOps" || !id.MatchString(ref[1]) || !id.MatchString(ref[2]) {
		return ""
	}
	return ref[2]
}

// MatchAdapters returns a usable binding only when it is unique.
func (p Policy) MatchAdapters(source, route, workflow string, o Observation) (Adapter, int) {
	var found Adapter
	hits := 0
	for _, a := range p.Adapters {
		if a.Route != route || a.Workflow != workflow || a.Source != source || a.Namespace != o.Namespace || a.Service != o.Service || a.Rule != o.Rule || o.Count < a.MinCount || a.MaxAgeSeconds < 1 {
			continue
		}
		if a.Frame != "" {
			if ok, e := regexp.MatchString(a.Frame, o.Frame); e != nil || !ok {
				continue
			}
		}
		hits++
		found = a
	}
	if hits != 1 {
		return Adapter{}, hits
	}
	return found, hits
}
func matches(rules []string, rule string) bool {
	for _, v := range rules {
		if v == rule || strings.HasSuffix(v, "*") && strings.HasPrefix(rule, strings.TrimSuffix(v, "*")) {
			return true
		}
	}
	return false
}

var workflowRef = regexp.MustCompile(`^Workflow/[a-z0-9][a-z0-9.-]*/[a-z0-9][a-z0-9.-]*$`)
var id = regexp.MustCompile("^[a-z0-9][-a-z0-9.]{0,119}$")

type Observation struct {
	Environment, Namespace, Service, Rule, Frame string
	Count                                        int
	At                                           time.Time
}
type Incident struct {
	DiagnosticTarget string `json:",omitempty"`
	// A closed attempt is not evidence of service recovery. Keep LastEvent,
	// Latest and Dispatched tied to the last actual dispatch.
	ClosedReason     string    `json:",omitempty"`
	ClosedRun        int64     `json:",omitempty"`
	HeldObservations int64     `json:",omitempty"`
	ClosedAt         time.Time `json:",omitzero"`

	AdmissionEvent        string    `json:",omitempty"`
	AdmissionRun          int64     `json:",omitempty"`
	AdmissionChecked      time.Time `json:",omitempty"`
	AdmissionError        string    `json:",omitempty"`
	ActionRevision        string
	Stream                string `json:",omitempty"`
	Ticket                string
	Latest, Dispatched    time.Time
	LastObserved, Cleared time.Time
	Open                  bool
	LastEvent             string
	Source                string
}
type Decision struct {
	Route    string
	Key      string
	Incident Incident
}

func Fingerprint(o Observation) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{o.Environment, o.Namespace, o.Service, o.Rule, o.Frame}, "|"))))[:24]
}

// Decide has no side effects. A failed publication must not advance the evidence cursor.
func (p Policy) Decide(s Source, o Observation, prev Incident, now time.Time) Decision {
	if !p.Enabled || s.Environment != o.Environment || p.Environments[o.Environment].Class == "" || !id.MatchString(o.Service) || !id.MatchString(o.Namespace) ||
		!id.MatchString(o.Rule) || strings.ContainsAny(o.Frame, "|\n\r") || len(o.Frame) > 180 || o.Count < max(p.Filter.MinCount, s.MinCount) || slices.Contains(p.Filter.Ignore, o.Rule) ||
		len(s.Namespaces) > 0 && !slices.Contains(s.Namespaces, o.Namespace) {
		return Decision{}
	}
	route := ""
	if matches(p.Filter.CodeRules, o.Rule) {
		route = "code"
	} else if matches(p.Filter.OpsRules, o.Rule) {
		route = "ops"
	}
	if route == "" {
		return Decision{}
	}
	key := Fingerprint(o)
	if prev.Ticket == "" {
		prev.Ticket = "INC-" + key
	}
	d := Decision{Key: key, Incident: prev}
	if o.At.IsZero() || o.At.After(now.Add(time.Minute)) || now.Sub(o.At) > time.Duration(p.Dedup.RetainHours)*time.Hour {
		return d
	}
	eligible := p.Admit(&d.Incident, o.At, now)
	if s.Mode == "sample" {
		revision := p.bindingRevision(s.Name, route, o)
		// Baseline legacy entries without replay. Only a missing binding becoming
		// unique may reopen a continuous incident, never an ordinary redeploy.
		if prev.Open && prev.ActionRevision == "unbound" && revision != "unbound" &&
			o.At.After(prev.LastObserved) && p.NewEvidence(prev, o.At, now) && now.Sub(o.At) <= time.Duration(p.Dedup.RetainHours)*time.Hour {
			eligible = true
		}
		if eligible || prev.ActionRevision == "" {
			d.Incident.ActionRevision = revision
		}
	}
	if !eligible {
		return d
	}
	d.Route = route
	d.Incident.Latest = o.At
	d.Incident.Dispatched = now
	d.Incident.Open = true
	d.Incident.Source = s.Name
	return d
}

func (p Policy) bindingRevision(source, route string, o Observation) string {
	if p.SystemRouting {
		return "system"
	}
	seen := map[string]bool{}
	var refs []string
	for _, a := range p.Adapters {
		if a.Source == source && a.Route == route && !seen[a.Workflow] {
			seen[a.Workflow] = true
			refs = append(refs, a.Workflow)
		}
	}

	var found []Adapter
	for _, ref := range refs {
		a, n := p.MatchAdapters(source, route, ref, o)
		if n > 1 {
			return "unbound"
		}
		if n == 1 {
			found = append(found, a)
		}
	}
	if len(found) != 1 || len(found[0].Steps) == 0 {
		return "unbound"
	}
	raw, err := json.Marshal(found[0])
	if err != nil {
		return "unbound"
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// Event streams can refresh an ongoing condition much less frequently
// than log streams. Keep cadence in the Scheme, not in workload logic.
func (p Policy) quietSeconds(i *Incident) int {
	if n := p.Dedup.StreamQuietSeconds[i.Stream]; n > 0 {
		return n
	}
	return p.Dedup.QuietSeconds
}

// Admit keeps the observation watermark separate from the publication
// watermark. A continuous alert is a single episode even across restarts.
// Cleared is written only by a successful, complete observation.
func (p Policy) Admit(i *Incident, at, now time.Time) bool {
	if at.IsZero() || at.After(now.Add(time.Minute)) || now.Sub(at) > time.Duration(p.Dedup.RetainHours)*time.Hour {
		return false
	}
	if p.Dedup.QuietSeconds > 0 {
		if i.LastObserved.IsZero() && !i.Latest.IsZero() {
			i.LastObserved = i.Latest
			if i.Cleared.IsZero() {
				i.Open = true
			} // v1 stream ledger
		}
		// Re-evaluate a clearance from a shorter historical policy. A new
		// sample inside the longer interval proves that the prior episode
		// could not have gone quiet for that interval. Do not replay it.
		if !i.Open && !i.Latest.IsZero() && i.Cleared.After(i.Latest) && at.After(i.Cleared) &&
			at.Sub(i.Latest) < time.Duration(p.quietSeconds(i))*time.Second {
			i.Open = true
		}
		if at.After(i.LastObserved) {
			i.LastObserved = at
		}
		if i.Open || !at.After(i.Cleared) {
			return false
		}
	}
	return p.NewEvidence(*i, at, now)
}

// ObserveOwned attaches fresh evidence to a run that is already handling the
// same event. Keep the publication cursor and action revision intact so a
// newly authorized operation can still be dispatched after the owner exits.
func (p Policy) ObserveOwned(i *Incident, at time.Time) {
	if i.LastEvent == "" || !at.After(i.Cleared) || !at.After(i.Latest) {
		return
	}
	if at.After(i.LastObserved) {
		i.LastObserved = at
	}
	i.Open = true
	if p.Dedup.QuietSeconds <= 0 {
		i.Latest = at
	}
}

// ClearIfQuiet never advances on a partial/failed sample, or a stale
// checkpoint. A repeated old record cannot reopen an incident after clearing.
func (p Policy) ClearIfQuiet(i *Incident, checked time.Time) {
	if p.Dedup.QuietSeconds <= 0 || !i.Open || i.LastObserved.IsZero() || checked.Before(i.LastObserved.Add(time.Duration(p.quietSeconds(i))*time.Second)) {
		return
	}
	i.Open = false
	i.Cleared = checked
}

// NewEvidence is shared by the polling and streaming sources.
func (p Policy) NewEvidence(prev Incident, at, now time.Time) bool {
	return !at.IsZero() && !at.After(now.Add(time.Minute)) && now.Sub(at) <= time.Duration(p.Dedup.RetainHours)*time.Hour &&
		at.After(prev.Latest) && !now.Before(prev.Dispatched.Add(time.Duration(p.Dedup.CooldownSeconds)*time.Second))
}

type Health struct {
	DiagnosticClosed int `json:",omitempty"`

	Name, Environment, Provider, Ops, Status                 string
	Checked                                                  time.Time
	LastSuccess                                              time.Time
	FirstFailure                                             time.Time
	Candidates, Published, Suppressed, Filtered, Unsupported int
}

func (h *Health) Observe(s Source, status string, now time.Time) {

	h.DiagnosticClosed = 0
	h.Candidates, h.Published, h.Suppressed, h.Filtered, h.Unsupported = 0, 0, 0, 0, 0
	h.RecordStatus(s, status, now)
}

func (h *Health) RecordStatus(s Source, status string, now time.Time) {
	h.Name, h.Environment, h.Provider, h.Ops, h.Status, h.Checked = s.Name, s.Environment, s.Provider, s.Ops, status, now
	if status == "ok" {
		h.LastSuccess = now
		h.FirstFailure = time.Time{}
	} else if h.FirstFailure.IsZero() {
		h.FirstFailure = now
	}
}

type Ledger struct {
	Sources map[string]Health
	Cases   map[string]Incident
}

func Load(file string) (Ledger, error) {
	l := Ledger{Sources: map[string]Health{}, Cases: map[string]Incident{}}
	b, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return l, nil
	}
	if err != nil || json.Unmarshal(b, &l) != nil || l.Cases == nil || l.Sources == nil {
		return l, errors.New("Collector checkpoint unavailable")
	}
	return l, nil
}
func (l Ledger) Save(file string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(file), "collector-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(l)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), file)
}

// A newly installed signature format can encounter the tail of the old
// rolling window. Do not republish evidence already covered by that cursor.
// Never reuse the broad ticket or its quiet period for *new* evidence.
func CoveredByLegacy(cases map[string]Incident, source string, o Observation) bool {
	if o.At.IsZero() || !strings.HasPrefix(o.Frame, "sig-v1:") {
		return false
	}
	o.Frame = ""
	prev, ok := cases[Fingerprint(o)]
	return ok && prev.Source == source && prev.Ticket != "" && (!o.At.After(prev.LastObserved) || !o.At.After(prev.Latest))
}
