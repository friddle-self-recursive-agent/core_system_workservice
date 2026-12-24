package apiserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/metricsinfo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

func TestSystemObservationsSeparateScopeAndSystem(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	objects := &fakeObjSrc{objs: []*repository.Object{
		{Kind: "ServiceDesc", Name: "app", Scope: "blue", Content: []byte("spec: {concepts: {metrics: [requests, missing]}}")},
		{Kind: "ServiceInstance", Name: "pod", Scope: "green", Content: []byte("metadata: {labels: {system: app}}\nspec: {metricsInfo: {queries: {load: private-query}}}\nstatus: {phase: InSync, lastHeartbeat: '" + now.Format(time.RFC3339) + "', metrics: {load: {value: 0}, hidden: 33}}")},
		{Kind: "ServiceInstance", Name: "pod", Scope: "green", Content: []byte("metadata: {labels: {system: other}}\nstatus: {phase: Failed}")},
	}}
	store := metricsinfo.NewStore()
	store.Record(metricsinfo.Sample{Metric: "missing", Value: 42})
	for _, r := range []metricsinfo.SystemSample{
		{System: "app", Scope: "blue", Metric: "requests", Value: 7, At: now},
		{System: "app", Scope: "green", Metric: "requests", Value: 11, At: now},
		{System: "app", Scope: "blue", Metric: "requests", Value: 99, At: now.Add(-time.Second)},
		{System: "other", Scope: "blue", Metric: "requests", Value: 88, At: now},
	} {
		store.RecordSystem(r)
	}
	view, err := observeSystem(context.Background(), objects, nil, store, "app", "", now)
	if err != nil || len(view.Instances) != 1 || !view.Instances[0].Fresh || view.Instances[0].Phase != "InSync" || len(view.Metrics) != 4 {
		t.Fatalf("%+v %v", view, err)
	}
	b, _ := json.Marshal(view)
	if strings.Contains(string(b), "private-query") || strings.Contains(string(b), "hidden") {
		t.Fatal("exposed internal fields")
	}
	expected := map[string]float64{"blue/requests": 7, "green/requests": 11, "green/load": 0}
	for _, m := range view.Metrics {
		if m.Name == "missing" {
			if m.Value != nil {
				t.Fatal("global value leaked")
			}
			continue
		}
		k := m.Scope + "/" + m.Name
		if v, ok := expected[k]; !ok || m.Value == nil || *m.Value != v {
			t.Fatal(m)
		}
		delete(expected, k)
	}
	if len(expected) != 0 {
		t.Fatal(expected)
	}
	blue, err := observeSystem(context.Background(), objects, nil, store, "app", "blue", now)
	if err != nil || len(blue.Instances) != 0 || len(blue.Metrics) != 2 {
		t.Fatal(blue, err)
	}
	if _, ok := store.Query(metricsinfo.Query{Metric: "requests", Agg: "last"}); ok {
		t.Fatal("scoped sample leaked to global query")
	}
}

func TestSystemObservationScopesIndependentOfStorage(t *testing.T) {
	src := &fakeObjSrc{objs: []*repository.Object{
		{Kind: "ServiceInstance", Name: "worker", Scope: "sample/worker", Content: []byte(`---
metadata: {labels: {scope: dev}}
---
spec: {metricsInfo: {queries: {latency: query}}}
status:
  metrics:
    latency: [{scope: dev, value: 1}, {scope: ops, value: 0, at: "2026-01-01T02:03:04Z"}]
`)},
	}}
	got, err := observeSystem(context.Background(), src, nil, nil, "sample", "ops", time.Now())
	if err != nil || len(got.Instances) != 0 || len(got.Metrics) != 1 {
		t.Fatal(got, err)
	}
	m := got.Metrics[0]
	if m.Scope != "ops" || m.Instance != "worker" || m.Value == nil || *m.Value != 0 || m.At == "" {
		t.Fatal(m)
	}
}
