package lifecycle

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/collector"
	"testing"
)

func TestCollectorOwner(t *testing.T) {
	a := &Object{Kind: "ServiceInstance", Scope: "ledger", Name: "unit", Content: []byte("metadata:\n  labels: {cluster: lab, namespace: demo, environment: demo, workload: api}")}
	b := &Object{Kind: "ServiceInstance", Scope: "api", Name: "other", Content: []byte("metadata:\n  labels: {cluster: live, namespace: demo}")}
	o := collector.Observation{Environment: "lab", Namespace: "demo", Service: "api"}
	for _, k := range []string{"lab", "live", "other"} {
		o.Environment = k
		got, e := CollectorOwner([]*Object{a, b}, o)
		if k == "lab" && got != a || k == "live" && got != b || k == "other" && e == nil {
			t.Fatal(k, got, e)
		}
	}
	o.Environment = "lab"
	if _, e := CollectorOwner([]*Object{a, a}, o); e == nil {
		t.Fatal("ambiguous owner")
	}
	o.Service = "api-extra"
	if _, e := CollectorOwner([]*Object{a}, o); e == nil {
		t.Fatal("prefix match")
	}
}
