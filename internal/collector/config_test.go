package collector

import (
	"path/filepath"
	"testing"
	"time"
)

func TestPolicyValidation(t *testing.T) {
	if p, e := Decode(nil); e != nil || p.Enabled {
		t.Fatal("absent policy enabled")
	}
	s := Source{Name: "logs", Environment: "east", Mode: "sample", Ops: "ConnectorOps/demo/reader", Provider: "Provider/demo/logs", Operation: "inspect", Namespaces: []string{"workers"}}
	raw := map[string]any{"kind": "Collector", "agent": "Agent/global/reader", "involved": "WorkService/global/telemetry", "stateFile": filepath.Join(t.TempDir(), "collector.json"), "enabled": true, "intervalSeconds": 120, "environments": map[string]Lane{"east": {Class: "test", Event: "Fault", Workflow: "Workflow/demo/service"}}, "filter": map[string]any{"minCount": 1}, "dedup": map[string]any{"key": []string{"environment", "namespace", "service", "rule", "frame"}, "quietSeconds": 120, "retainHours": 6, "reuseTicket": true, "requireNewEvidence": true}, "sources": []Source{s}}
	if _, e := Decode(raw); e != nil {
		t.Fatal(e)
	}
	raw["metrics"] = map[string]any{"enabled": true, "retentionDays": 91}
	if _, err := Decode(raw); err == nil {
		t.Fatal("unbounded retention")
	}
	raw["metrics"] = map[string]any{"enabled": true, "retentionDays": 14}
	if p, err := Decode(raw); err != nil || p.Metrics.RetentionDays != 14 || !p.Metrics.Enabled {
		t.Fatal(p.Metrics, err)
	}
	raw["sources"] = []Source{s, s}
	if _, e := Decode(raw); e == nil {
		t.Fatal("duplicate sources accepted")
	}
	s.Operation = "mutate"
	raw["sources"] = []Source{s}
	if _, e := Decode(raw); e == nil {
		t.Fatal("write operation accepted")
	}
	s.Operation = "inspect"
	s.Namespaces = nil
	raw["sources"] = []Source{s}
	if _, e := Decode(raw); e == nil {
		t.Fatal("scope missing")
	}
}

func TestAccessLogScopeAndThreshold(t *testing.T) {
	table := &LogTable{HTTP: &HTTPAccess{Service: "edge", NamespaceField: "ns", StatusField: "status", UpstreamField: "backend"}}
	s := Source{Name: "requests", Environment: "east", Mode: "sample", Ops: "ConnectorOps/demo/reader", Provider: "Provider/demo/logs", Operation: "inspect", Namespaces: []string{"proxy"}, LogTable: table, MinCount: 3}
	raw := map[string]any{"kind": "Collector", "agent": "Agent/global/reader", "involved": "WorkService/global/read", "stateFile": filepath.Join(t.TempDir(), "collector.json"), "enabled": true, "intervalSeconds": 120, "environments": map[string]Lane{"east": {Class: "test", Event: "Fault", Workflow: "Workflow/demo/service"}}, "filter": map[string]any{"minCount": 1, "opsRules": []string{"http-5xx"}}, "dedup": map[string]any{"key": []string{"environment", "namespace", "service", "rule", "frame"}, "quietSeconds": 120, "retainHours": 6, "reuseTicket": true, "requireNewEvidence": true}, "sources": []Source{s}}
	if _, err := Decode(raw); err == nil {
		t.Fatal("missing selector allowed")
	}
	table.Selector = &LogSelector{Column: "raw", Path: []string{"node"}, Values: []string{"east-node"}}
	p, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	o := Observation{Environment: "east", Namespace: "proxy", Service: "edge", Rule: "http-5xx", At: now, Count: 2}
	if d := p.Decide(s, o, Incident{}, now); d.Route != "" {
		t.Fatal("below threshold")
	}
	o.Count = 3
	if d := p.Decide(s, o, Incident{}, now); d.Route != "ops" {
		t.Fatal("threshold missed")
	}
	table.HTTP.StatusField = "oops!"
	if _, err = Decode(raw); err == nil {
		t.Fatal("unsafe identifier")
	}
}
