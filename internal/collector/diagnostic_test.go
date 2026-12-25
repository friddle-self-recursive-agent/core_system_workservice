package collector

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestDiagnosticClosurePersistsUntilBindingAndFreshObservation(t *testing.T) {
	p := Policy{Enabled: true, Environments: map[string]Lane{"qa": {Class: "test"}, "live": {Class: "production"}}}
	p.Filter.DiagnosticRules = []string{"panic"}
	p.Filter.CodeRules = []string{"panic", "other"}
	p.Dedup.QuietSeconds = 600
	p.Dedup.CooldownSeconds = 300
	p.Dedup.RetainHours = 24
	s := Source{Name: "log", Environment: "qa", Mode: "sample"}
	o := Observation{Environment: "qa", Namespace: "demo", Service: "app", Rule: "panic", Frame: "a.go:1", Count: 1, At: time.Now().UTC()}
	var prev Incident
	decide := func(wantHold bool) Decision {
		t.Helper()
		d := p.Decide(s, o, prev, o.At)
		if p.GateDiagnosis(s, o, prev, &d, o.At) != wantHold || (d.Route == "") != wantHold {
			t.Fatal(d)
		}
		return d
	}
	first := decide(true)
	if first.Incident.Open || first.Incident.LastEvent != "" || first.Incident.HeldObservations != 1 || first.Incident.ClosedReason == "" {
		t.Fatal(first)
	}
	path := filepath.Join(t.TempDir(), "collector.json")
	ledger := Ledger{Cases: map[string]Incident{first.Key: first.Incident}, Sources: map[string]Health{}}
	if err := ledger.Save(path); err != nil {
		t.Fatal(err)
	}
	saved, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	prev = saved.Cases[first.Key]
	if again := decide(true); again.Incident.HeldObservations != 1 {
		t.Fatal("recounted same sample")
	}
	o.At = o.At.Add(time.Hour)
	o.Count = 99
	prev = decide(true).Incident
	if prev.HeldObservations != 2 || prev.Ticket != first.Incident.Ticket || !prev.RetentionAnchor().Equal(o.At) {
		t.Fatal(prev)
	}
	adapter := Adapter{Source: s.Name, Workflow: "Workflow/demo/child", Route: "code", Namespace: o.Namespace, Service: o.Service, Rule: o.Rule, MaxAgeSeconds: 100, Steps: map[string]json.RawMessage{"read": json.RawMessage(`{"provider":"Provider/demo/data"}`)}}
	p.Adapters = []Adapter{adapter}
	decide(true)
	o.At = o.At.Add(time.Minute)
	prev = decide(false).Incident
	if prev.ClosedReason != "" || prev.Ticket != first.Incident.Ticket {
		t.Fatal(prev)
	}
	prev.CloseDiagnosis("diagnostic-blocked", 17, o.At)
	o.At = o.At.Add(time.Hour)
	prev = decide(true).Incident
	if prev.ClosedRun != 17 {
		t.Fatal(prev)
	}
	adapter.Steps["read"] = json.RawMessage(`{"provider":"Provider/demo/next"}`)
	o.At = o.At.Add(time.Hour)
	decide(false)
	prev = Incident{}
	o.Frame = "a.go:2"
	if d := decide(false); d.Incident.Ticket == first.Incident.Ticket {
		t.Fatal("different frame merged")
	}
	p.Adapters = nil
	o.Rule = "other"
	decide(false)
	o.Rule = "panic"
	o.Environment = "live"
	s.Environment = "live"
	decide(false)
}
