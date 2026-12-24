package metricsinfo

import (
	"math"
	"slices"
	"strings"
	"time"
)

type SystemSample struct {
	System, Scope, Instance, Metric string
	Value                           float64
	At                              time.Time
}
type seriesKey struct{ scope, instance, metric string }

// RecordSystem retains one latest reading per scoped series. Do not feed the
// global threshold stream with samples from unrelated systems.
func (s *Store) RecordSystem(m SystemSample) {
	if s == nil || m.System == "" || m.Scope == "" || m.Metric == "" || math.IsNaN(m.Value) || math.IsInf(m.Value, 0) {
		return
	}
	if m.At.IsZero() {
		m.At = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.systems == nil {
		s.systems = make(map[string]map[seriesKey]SystemSample)
	}
	series := s.systems[m.System]
	if series == nil {
		series = make(map[seriesKey]SystemSample)
		s.systems[m.System] = series
	}
	key := seriesKey{m.Scope, m.Instance, m.Metric}
	if prev, ok := series[key]; ok {
		if !m.At.After(prev.At) {
			return
		}
	} else if len(series) >= ringCap {
		return
	}
	series[key] = m
}

func (s *Store) SystemSamples(system string) []SystemSample {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]SystemSample, 0, len(s.systems[system]))
	for _, m := range s.systems[system] {
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b SystemSample) int {
		if c := strings.Compare(a.Scope, b.Scope); c != 0 {
			return c
		}
		if c := strings.Compare(a.Instance, b.Instance); c != 0 {
			return c
		}
		return strings.Compare(a.Metric, b.Metric)
	})
	return out
}
