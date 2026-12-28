package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/monitor"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/collector"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/metricsinfo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type collectedSignal struct {
	Kind      string          `json:"kind"`
	Source    string          `json:"source"`
	Connector string          `json:"connector"`
	Ticket    string          `json:"ticket"`
	Route     string          `json:"route"`
	Finding   monitor.Finding `json:"finding"`
}

// Resolve only read-only provider/operation pairs in the reader's own scope.
// The scheduler does not fabricate a workflow run or reuse a node's authority.
func (b *nodeExecuteBridge) collectSource(ctx context.Context, p collector.Policy, s collector.Source) (monitor.Result, string) {
	var empty monitor.Result
	if s.Operation != "inspect" || s.Mode == "stream" {
		return empty, "unsupported-operation"
	}
	if b.repo == nil || b.documentSecrets == nil {
		return empty, "reader-unavailable"
	}

	agentScope, agentName, ok := qualifiedRuntimeRef(p.Agent, schemelib.KindAgent)
	if !ok {
		return empty, "unsupported-reader"
	}
	agent, e := b.repo.Get(ctx, schemelib.KindAgent, agentScope, agentName)
	if e != nil || agent == nil {
		return empty, "reader-missing"
	}
	ctx = agentDocumentContext(ctx, agent, b.sch, b.runtimePermission.Load())
	scope, name, ok := qualifiedRuntimeRef(s.Provider, schemelib.KindProvider)
	opsScope, connector, valid := qualifiedRuntimeRef(s.Ops, schemelib.KindConnectorOps)
	if !ok || !valid || scope != opsScope {
		return empty, "unsupported-binding"
	}
	if !repository.DocumentAllowed(ctx, scope, "read") || !repository.DocumentAllowed(ctx, scope, "call") {
		return empty, "reader-denied"
	}
	provider, e := b.repo.Get(ctx, schemelib.KindProvider, scope, name)
	if e != nil || provider == nil {
		return empty, "provider-missing"
	}

	obj, e := b.repo.Get(ctx, schemelib.KindConnectorOps, opsScope, connector)
	if e != nil || obj == nil {
		return empty, "ops-missing"
	}
	ops := scheme.SpecOfYAMLDoc(obj.Content)
	names, _ := ops["ops"].([]any)
	bindings, _ := ops["config"].(map[string]any)
	providers, _ := bindings["providers"].(map[string]any)
	if providers[s.Environment] != s.Provider {
		return empty, "ops-provider-unbound"
	}
	service, _ := ops["workservice"].(string)
	if !slices.Contains(names, any(s.Operation)) || service == "" || !strings.HasSuffix(p.Involved, "/"+service) {
		return empty, "operation-denied"
	}
	ds := scheme.SpecOfYAMLDoc(provider.Content)
	cfg, _ := ds["config"].(map[string]any)
	if ds["connector"] != connector || cfg["environment"] != s.Environment || cfg["mode"] != "read-only" || ds["remote"] != nil {
		return empty, "binding-mismatch"
	}
	auth, _ := ds["auth"].(map[string]any)
	secret, _ := auth["secret"].(map[string]any)
	ref, _ := secret["source"].(string)
	if !strings.HasPrefix(ref, "secret:document/") {
		return empty, "binding-missing"
	}
	raw, e := b.documentSecrets.Resolve(ref, scope, true)
	if e != nil || !json.Valid([]byte(raw)) {
		return empty, "binding-invalid"
	}
	c, ok := connectors.LookupOpsConnector(connector)
	if !ok || !connectors.HasOp(c, s.Operation) {
		return empty, "unsupported-operation"
	}
	key := s.Name
	reader, ok := c.(monitor.Sampler)
	if !ok {
		return empty, "unsupported-reader"
	}
	r, e := reader.InspectSample(ctx, monitor.Sample{LogTable: s.LogTable, Key: key, Checks: s.Checks, Environment: s.Environment, Namespaces: s.Namespaces, Config: json.RawMessage(raw), Settings: cfg})
	if e != nil {
		return empty, "collection-failed"
	}
	status, _ := r.Summary[key]["status"].(string)
	if !monitorID.MatchString(status) {
		return empty, "unsupported-response"
	}
	if status == "ok" && r.Summary[key]["partial"] == true {
		status = "partial"
	}
	return r, status
}

// A stream's own reader owns its cadence. Check only matching, completed
// receipts and never turn a successful scheduler tick into source health.
func (b *nodeExecuteBridge) streamHealth(p collector.Policy, s collector.Source, previous collector.Health, now time.Time) collector.Health {
	state, _, err := readInnerDevOpsState(b.sch)
	interval, parseErr := time.ParseDuration(state.Monitor.PollInterval)
	var checkpoint struct {
		Latest struct {
			At                  time.Time
			Error               string
			Provider, Connector string
			Watches             []struct {
				Namespace string
				Sample    *struct {
					Namespace       string
					LogReadFailures int
				}
			}
		}
	}
	if err != nil || !state.Monitor.Enabled || parseErr != nil || interval <= 0 || readInnerDevOpsJSON(filepath.Join(state.StateDir, "monitor", "checkpoint.json"), &checkpoint) != nil {
		previous.Observe(s, "missing-stream-receipt", now)
		return previous
	}
	receipt := checkpoint.Latest
	if receipt.At.IsZero() || receipt.At.After(now.Add(time.Minute)) || now.Sub(receipt.At) > interval+time.Duration(p.IntervalSeconds)*time.Second {
		previous.Observe(s, "stale-stream", now)
		return previous
	}
	ready := map[string]bool{}
	for _, w := range receipt.Watches {
		if w.Sample != nil && w.Sample.Namespace == w.Namespace && w.Sample.LogReadFailures == 0 {
			ready[w.Namespace] = true
		}
	}
	status := "ok"
	if receipt.Error != "" || len(s.Namespaces) == 0 || !strings.HasSuffix(s.Provider, "/"+receipt.Provider) || s.Connector() != receipt.Connector {
		status = "receipt-mismatch"
	}
	for _, ns := range s.Namespaces {
		if !ready[ns] {
			status = "partial"
		}
	}
	previous.Observe(s, status, receipt.At)
	return previous
}

func (b *nodeExecuteBridge) runCollectors(ctx context.Context, pub *eventpub.Publisher, metrics *metricsinfo.Store) {
	for ctx.Err() == nil {
		p, err := b.sch.CollectorPolicy()
		wait := 30 * time.Second
		if err == nil && p.Enabled {
			started := time.Now()
			err = b.collectorSample(ctx, pub, p, metrics)
			wait = max(time.Second, time.Duration(p.IntervalSeconds)*time.Second-time.Since(started))
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("collector: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

type sampleResult struct {
	source  collector.Source
	result  monitor.Result
	status  string
	checked time.Time
}

// Reads are independent. A single writer folds them into the durable ledger.
func (b *nodeExecuteBridge) collectorSample(ctx context.Context, pub *eventpub.Publisher, p collector.Policy, metrics *metricsinfo.Store) error {
	ledger, err := collector.Load(p.StateFile)
	if err != nil {
		return err
	}
	var readings []collector.Reading
	active := map[string]bool{}
	pending := make(chan collector.Source, len(p.Sources))
	for _, s := range p.Sources {
		active[s.Name] = true
		if s.Mode == "stream" {
			at := time.Now().UTC()
			ledger.Sources[s.Name] = b.streamHealth(p, s, ledger.Sources[s.Name], at)
			if p.Metrics.Enabled {
				readings = append(readings, collector.Readings(ledger.Sources[s.Name], nil, true, at))
			}
		} else {
			pending <- s
		}
	}
	close(pending)
	results := make(chan sampleResult, len(p.Sources))
	var readers sync.WaitGroup
	for range min(4, len(p.Sources)) {
		readers.Go(func() {
			for s := range pending {
				if ctx.Err() != nil {
					return
				}
				probe, cancel := context.WithTimeout(ctx, 45*time.Second)
				result, status := b.collectSource(probe, p, s)
				cancel()
				results <- sampleResult{s, result, status, time.Now().UTC()}
			}
		})
	}
	go func() { readers.Wait(); close(results) }()
	for sample := range results {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		current, e := b.sch.CollectorPolicy()
		if e != nil || !current.Enabled || !reflect.DeepEqual(p, current) {
			return errors.New("policy changed during sample, discarding remaining results")
		}
		s := sample.source
		previous := ledger.Sources[s.Name]
		health := collector.Health{LastSuccess: previous.LastSuccess, FirstFailure: previous.FirstFailure}
		health.Checked = sample.checked
		health.Status = sample.status

		if sample.status == "ok" || sample.status == "partial" {
			b.processObservations(pub, p, s, sample.result, &ledger, &health)
		}
		health.RecordStatus(s, health.Status, sample.checked)
		ledger.Sources[s.Name] = health
		if p.Metrics.Enabled {
			readings = append(readings, collector.Readings(health, sample.result.Summary[s.Name], false, sample.checked))
		}
		if err = ledger.Save(p.StateFile); err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	maps.DeleteFunc(ledger.Sources, func(name string, _ collector.Health) bool { return !active[name] })
	maps.DeleteFunc(ledger.Cases, func(_ string, v collector.Incident) bool {
		return time.Since(v.RetentionAnchor()) > time.Duration(p.Dedup.RetainHours)*time.Hour && (!v.Open || !active[v.Source] || p.Dedup.QuietSeconds == 0)
	})
	if err := ledger.Save(p.StateFile); err != nil {
		return err
	}
	if len(readings) == 0 {
		return nil
	}
	return collector.SaveReadings(ctx, p.StateFile, p.Metrics.RetentionDays, time.Now(), readings, func(name string, value float64, at time.Time) {
		metrics.Record(metricsinfo.Sample{Metric: name, Value: value, Window: at.UTC().Format(time.DateOnly)})
	})
}

func (b *nodeExecuteBridge) processObservations(pub *eventpub.Publisher, p collector.Policy, s collector.Source, r monitor.Result, ledger *collector.Ledger, h *collector.Health) {
	lane := p.Environments[s.Environment]
	eventType, e := b.sch.LookupEventType(lane.Event)
	_, name, qualified := qualifiedRuntimeRef(lane.Workflow, "Workflow")
	if !qualified || e != nil || eventType == nil || eventType.Source != eventpub.SourceConnector || eventType.Route != "workflows/"+name {
		h.Status = "event-binding-mismatch"
		return
	}
	applyObservations(p, s, r.Items, ledger, h, b.runs.EventBusy, func(signal collectedSignal, key string) (string, bool, error) {
		if b.events == nil || pub == nil {
			return "", false, errors.New("archive-unavailable")
		}
		prior, err := b.events.QueryEvents(opslog.EventQuery{DedupKey: key, Limit: 1, ShowInfra: true})
		if err != nil {
			return "", false, errors.New("archive-unavailable")
		}
		if len(prior) > 0 {
			ev := prior[0]
			if ev.EventID == "" || ev.Type != lane.Event || ev.Source != eventpub.SourceConnector || ev.Involved != p.Involved {
				return "", false, errors.New("event-conflict")
			}
			return ev.EventID, false, nil
		}
		body, err := json.Marshal(signal)
		if err != nil {
			return "", false, errors.New("invalid-observation")
		}
		ev, err := pub.PublishAs(eventpub.Request{Type: lane.Event, Involved: p.Involved, DedupKey: key, Note: string(body)}, eventpub.SourceConnector)
		if err != nil || ev.ID == "" {
			return "", false, errors.New("dispatch-error")
		}
		return ev.ID, true, nil
	})
}

type publishFinding func(collectedSignal, string) (id string, published bool, err error)

func applyObservations(p collector.Policy, s collector.Source, items []monitor.Finding, ledger *collector.Ledger, h *collector.Health, busy func(string) bool, publish publishFinding) {
	now := h.Checked
	seen := map[string]bool{}
	for _, item := range items {
		h.Candidates++
		at, _ := time.Parse(time.RFC3339Nano, item.ObservedAt)
		o := collector.Observation{Environment: item.Environment, Namespace: item.Namespace, Service: item.Service, Rule: item.Rule, Frame: item.Frame, Count: item.Count, At: at}
		key := collector.Fingerprint(o)
		old := ledger.Cases[key]
		if old.Ticket == "" && collector.CoveredByLegacy(ledger.Cases, s.Name, o) {
			h.Suppressed++
			continue
		}
		if s.Mode == "active" && item.ObservedAt == "" {
			if old.Open {
				o.At = old.Latest
			} else {
				o.At = now
			}
			item.ObservedAt = o.At.Format(time.RFC3339Nano)
		}
		d := p.Decide(s, o, old, now)
		if d.Key == "" {
			h.Filtered++
			continue
		}
		seen[key] = true
		if o.At.IsZero() || o.At.After(now.Add(time.Minute)) {
			h.Status = "partial"
			h.Unsupported++
			continue
		}
		if d.Route == "" {
			if old.Ticket != "" {
				ledger.Cases[key] = d.Incident
			}
			h.Suppressed++
			continue
		}
		if busy(old.LastEvent) {
			p.ObserveOwned(&old, o.At)
			ledger.Cases[key] = old
			h.Suppressed++
			continue
		}
		if p.GateDiagnosis(s, o, old, &d, now) {
			ledger.Cases[key] = d.Incident
			h.DiagnosticClosed++
			h.Suppressed++
			h.Unsupported++
			continue
		}
		signal := collectedSignal{Kind: "Collector", Source: s.Name, Connector: s.Connector(), Ticket: d.Incident.Ticket, Route: d.Route, Finding: item}
		ev, fresh, err := publish(signal, fmt.Sprintf("collector:%s:%d", key, o.At.UnixNano()))
		if err != nil {
			h.Status = err.Error()
			continue
		}
		if fresh {
			h.Published++
		} else {
			h.Suppressed++
		}
		d.Incident.LastEvent = ev
		if ev != old.LastEvent {
			d.Incident.AdmissionRun = 0
			d.Incident.AdmissionEvent, d.Incident.AdmissionError = "", ""
			d.Incident.AdmissionChecked = time.Time{}
		}
		ledger.Cases[key] = d.Incident
	}
	if (s.Mode == "active" || p.Dedup.QuietSeconds > 0) && h.Status == "ok" {
		for k, v := range ledger.Cases {
			if v.Source != s.Name || seen[k] {
				continue
			}
			if p.Dedup.QuietSeconds > 0 {
				p.ClearIfQuiet(&v, now)
			} else {
				v.Open = false
			}
			ledger.Cases[k] = v
		}
	}
}
