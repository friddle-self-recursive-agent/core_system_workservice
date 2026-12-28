package collector

import (
	"math"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestCollectorReadings(t *testing.T) {
	now := time.Now().UTC()
	h := Health{Name: "example", Checked: now, Status: "ok", Candidates: 2, Suppressed: 1, Published: 1}
	summary := map[string]any{"logs": float64(49), "matched": float64(0), "untrusted": float64(41), "sampled": math.Inf(1)}
	row := Readings(h, summary, false, now)
	for _, bad := range []string{"untrusted", "sampled", "firing"} {
		if _, ok := row.Values[bad]; ok {
			t.Fatal(bad)
		}
	}
	if v, ok := row.Values["matched"]; !ok || v != 0 || row.Values["logs"] != 49 || row.Values["published"] != 1 {
		t.Fatal(row)
	}
	if _, ok := Readings(h, summary, true, now).Values["published"]; ok {
		t.Fatal("stream receipt is not a new delivery")
	}
	h.Status = "partial"
	partial := Readings(h, summary, false, now)
	if _, ok := partial.Values["matched"]; ok || partial.Values["partial"] != 1 {
		t.Fatal(partial)
	}
	h.Status = "provider-missing"
	if v := Readings(h, summary, false, now).Values; !reflect.DeepEqual(v, map[string]float64{"up": 0, "partial": 0, "checked_unix": float64(now.Unix())}) {
		t.Fatal(v)
	}
	file := filepath.Join(t.TempDir(), "collector.json")
	n := 0
	save := func(at time.Time, b ...Reading) error {
		return SaveReadings(t.Context(), file, 2, at, b, func(k string, v float64, _ time.Time) {
			if k == "collector.example.logs" && v == 49 {
				n++
			}
		})
	}
	if err := save(now, row, row); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if err := save(now, row); err != nil || n != 1 {
		t.Fatal("duplicate", n, err)
	}
	newer := row
	newer.At = now.Add(time.Hour)
	bad := Reading{Source: row.Source, At: now, Values: map[string]float64{"invalid/key": 1}}
	if err := save(newer.At, newer, bad); err == nil || n != 1 {
		t.Fatal("rollback")
	}
	if err := save(newer.At, newer); err != nil || n != 2 {
		t.Fatal("new window", n, err)
	}
	if err := save(now.AddDate(0, 0, 3), row); err != nil || n != 2 {
		t.Fatal("expired", n, err)
	}
	if err := save(now, row); err != nil || n != 3 {
		t.Fatal("prune", n, err)
	}
}
