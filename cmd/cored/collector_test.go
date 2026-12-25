package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/monitor"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/collector"
)

func TestCollectorObservationLifecycle(t *testing.T) {
	p := collector.Policy{Enabled: true, Environments: map[string]collector.Lane{"east": {Class: "test"}}}
	p.Filter.MinCount = 2
	p.Filter.CodeRules = []string{"fault"}
	p.Filter.OpsRules = []string{"alert-*"}
	p.Dedup.RetainHours = 2
	p.Dedup.QuietSeconds = 90
	p.Dedup.CooldownSeconds = 60
	src := collector.Source{Name: "logs", Environment: "east", Mode: "sample", Namespaces: []string{"lab"}, Ops: "ConnectorOps/group/logs"}
	path := filepath.Join(t.TempDir(), "collector.json")
	state, e := collector.Load(path)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	row := monitor.Finding{Namespace: "lab", Environment: "east", Service: "app", Count: 3, Rule: "fault", ObservedAt: now.Format(time.RFC3339Nano)}
	var sent []collectedSignal
	var fail, owned bool
	publish := func(signal collectedSignal, key string) (string, bool, error) {
		if fail {
			return "", false, errors.New("archive-unavailable")
		}
		sent = append(sent, signal)
		return fmt.Sprint(len(sent)), true, nil
	}
	run := func(status string, items ...monitor.Finding) collector.Health {
		h := collector.Health{Status: status, Checked: now}
		applyObservations(p, src, items, &state, &h, func(id string) bool { return id != "" && owned }, publish)
		return h
	}
	filtered := row
	filtered.Namespace = "outside"
	low := row
	low.Count = 1
	if h := run("ok", filtered, low); h.Filtered != 2 || len(state.Cases) != 0 {
		t.Fatal(h)
	}
	fail = true
	if h := run("ok", row); h.Status != "archive-unavailable" || len(state.Cases) != 0 {
		t.Fatal("failed publication moved cursor")
	}
	fail = false
	if h := run("ok", row, row); h.Published != 1 || h.Suppressed != 1 {
		t.Fatal(h)
	}
	if err := state.Save(path); err != nil {
		t.Fatal(err)
	}
	state, e = collector.Load(path)
	if e != nil {
		t.Fatal(e)
	}
	now = now.Add(2 * time.Minute)
	run("partial")
	row.ObservedAt = now.Format(time.RFC3339Nano)
	if h := run("ok", row); h.Published != 0 {
		t.Fatal("partial source rearmed alert")
	}
	now = now.Add(2 * time.Minute)
	run("ok")
	now = now.Add(time.Second)
	row.ObservedAt = now.Format(time.RFC3339Nano)
	if h := run("ok", row); h.Published != 1 || len(sent) != 2 || sent[0].Ticket != sent[1].Ticket {
		t.Fatal("new episode lost ticket")
	}
	other := row
	other.Frame = "different.go:12"
	if h := run("ok", other); h.Published != 1 || sent[2].Ticket == sent[0].Ticket {
		t.Fatal("distinct sites collapsed")
	}
	now = now.Add(2 * time.Minute)
	run("ok")
	now = now.Add(time.Second)
	owned = true
	other.ObservedAt = now.Format(time.RFC3339Nano)
	if h := run("ok", other); h.Suppressed != 1 || h.Published != 0 {
		t.Fatal("active run lost ownership")
	}
	src.Mode = "active"
	row.Rule = "alert-down"
	row.ObservedAt = ""
	if h := run("ok", row); h.Published != 1 || sent[len(sent)-1].Finding.ObservedAt == "" {
		t.Fatal("missing active alert receipt")
	}
	now = now.Add(3 * time.Minute)
	if h := run("ok", row); h.Suppressed != 1 {
		t.Fatal("continuous alert dispatched twice")
	}
}

func TestCollectorRejectsUnsupportedInputs(t *testing.T) {
	var b nodeExecuteBridge
	for _, op := range []string{"change", "restart", ""} {
		if _, reason := b.collectSource(t.Context(), collector.Policy{}, collector.Source{Operation: op}); reason != "unsupported-operation" {
			t.Fatal(reason)
		}
	}
}
