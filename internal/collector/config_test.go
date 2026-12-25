package collector

import (
	"path/filepath"
	"testing"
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
