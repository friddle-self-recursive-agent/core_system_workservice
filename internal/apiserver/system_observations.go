package apiserver

import (
	"bytes"
	"context"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/metricsinfo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type systemInstance struct {
	serviceInstanceRow
	Scope string `json:"scope"`
}
type systemReading struct {
	Name     string   `json:"name"`
	Scope    string   `json:"scope"`
	Instance string   `json:"instance,omitempty"`
	Value    *float64 `json:"value"`
	At       string   `json:"at,omitempty"`
}
type systemObservations struct {
	System    string           `json:"system"`
	Instances []systemInstance `json:"instances"`
	Metrics   []systemReading  `json:"metrics"`
}

type observedObject struct {
	Labels   map[string]string
	Metadata struct{ Labels map[string]string }
	Spec     struct {
		Concepts    struct{ Metrics []string }
		MetricsInfo struct{ Queries map[string]any } `yaml:"metricsInfo"`
		Observation struct{ Metrics []struct{ Name string } }
	}
	Status struct {
		Phase         string
		LastHeartbeat string `yaml:"lastHeartbeat"`
		Metrics       map[string]any
	}
}

func readObservation(o *repository.Object) (observedObject, bool) {
	var doc observedObject
	dec := yaml.NewDecoder(bytes.NewReader(o.Content))
	if dec.Decode(&doc) != nil {
		return doc, false
	}
	if bytes.HasPrefix(bytes.TrimSpace(o.Content), []byte("---")) {
		var body observedObject
		if dec.Decode(&body) == nil {
			doc.Spec, doc.Status = body.Spec, body.Status
		}
	}
	return doc, true
}

func observedNumber(v any) *float64 {
	var value float64
	switch x := v.(type) {
	case float64:
		value = x
	case int:
		value = float64(x)
	case uint64:
		value = float64(x)
	default:
		return nil
	}
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return nil
	}
	return &value
}

func scopedReading(name, scope, instance string, v any) systemReading {
	at := ""
	if m, ok := v.(map[string]any); ok {
		v = m["value"]
		if key, ok := m["scope"].(string); ok && strings.TrimSpace(key) != "" {
			scope = strings.TrimSpace(key)
		}
		switch stamp := m["at"].(type) {
		case time.Time:
			at = stamp.Format(time.RFC3339Nano)
		case string:
			if _, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
				at = stamp
			}
		}
	}
	return systemReading{name, scope, instance, observedNumber(v), at}
}

// Only project explicitly owned measurements. Storage scope and display
// group are different dimensions. A global counter cannot stand in for a
// system's observation even if the metric name is identical.
func observeSystem(ctx context.Context, objects ObjectSource, admitted func(string) bool, metrics MetricsFace, system, scope string, now time.Time) (systemObservations, error) {
	out := systemObservations{system, []systemInstance{}, []systemReading{}}
	accepted := func(s string) bool { return scope == "" || s == scope }
	for _, kind := range []string{schemelib.KindServiceDesc, schemelib.KindServiceInstance, schemelib.KindWorkService} {
		if admitted != nil && !admitted(kind) {
			continue
		}
		rows, err := objects.List(ctx, kind, "")
		if err != nil {
			return out, err
		}
		for _, o := range rows {
			if o == nil {
				continue
			}
			doc, ok := readObservation(o)
			if !ok {
				continue
			}
			owner := doc.Metadata.Labels["system"]
			if owner == "" {
				owner = doc.Labels["system"]
			}
			if owner == "" {
				owner, _, _ = strings.Cut(o.Scope, "/")
			}
			if kind == schemelib.KindServiceDesc {
				owner = o.Name
			}
			if owner != system || owner == "global" || owner == "builtin" {
				continue
			}
			// A runtime may publish the measurement scope independently of
			// its storage path (for example system/instance).
			metricScope := doc.Metadata.Labels["scope"]
			if metricScope == "" {
				metricScope = doc.Labels["scope"]
			}
			if metricScope == "" {
				metricScope = o.Scope
			}
			instance := ""
			if kind == schemelib.KindServiceInstance {
				instance = o.Name
				if accepted(metricScope) {
					out.Instances = append(out.Instances, systemInstance{heartbeatRow(o.Name, doc.Status.Phase, doc.Status.LastHeartbeat, now), metricScope})
				}
			}
			names := slices.Clone(doc.Spec.Concepts.Metrics)
			for key := range doc.Spec.MetricsInfo.Queries {
				names = append(names, key)
			}
			for _, decl := range doc.Spec.Observation.Metrics {
				names = append(names, decl.Name)
			}
			slices.Sort(names)
			for _, name := range slices.Compact(names) {
				if name == "" {
					continue
				}
				raw := doc.Status.Metrics[name]
				readings, multiple := raw.([]any)
				if !multiple || len(readings) == 0 {
					readings = []any{raw}
				}
				for _, value := range readings {
					row := scopedReading(name, metricScope, instance, value)
					if accepted(row.Scope) {
						out.Metrics = append(out.Metrics, row)
					}
				}
			}
		}
	}
	if src, ok := metrics.(interface {
		SystemSamples(string) []metricsinfo.SystemSample
	}); ok {
		for _, m := range src.SystemSamples(system) {
			if m.System != system || !accepted(m.Scope) {
				continue
			}
			row := systemReading{m.Metric, m.Scope, m.Instance, observedNumber(m.Value), m.At.UTC().Format(time.RFC3339)}
			i := slices.IndexFunc(out.Metrics, func(x systemReading) bool {
				return x.Name == row.Name && x.Scope == row.Scope && x.Instance == row.Instance
			})
			if i < 0 {
				out.Metrics = append(out.Metrics, row)
			} else if prev, err := time.Parse(time.RFC3339, out.Metrics[i].At); err != nil || m.At.After(prev) {
				out.Metrics[i] = row
			}
		}
	}
	return out, nil
}

func (l *systemLifecycle) observations(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !l.admin(r) {
		http.Error(w, "需要系统管理权限", 403)
		return
	}
	system := strings.TrimSpace(r.URL.Query().Get("system"))
	if system == "" {
		http.Error(w, "请选择系统", 400)
		return
	}
	view, err := observeSystem(l.context(r), l.objects, l.sch.ReadAdmitted, l.o.metrics, system, r.URL.Query().Get("scope"), time.Now())
	if err != nil {
		http.Error(w, "无法读取系统指标", 503)
		return
	}
	writeJSON(w, 200, view)
}
