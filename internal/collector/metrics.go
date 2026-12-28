package collector

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// MetricPolicy is opt-in. History is stored alongside the Collector ledger.
type MetricPolicy struct {
	Enabled       bool
	RetentionDays int
}

type Reading struct {
	Source string
	At     time.Time
	Values map[string]float64
}

// Readings use a fixed vocabulary. Never expose raw keys, error text, evidence
// or provider names as metric names. A failed read is not an empty result.
func Readings(h Health, summary map[string]any, stream bool, at time.Time) Reading {
	values := map[string]float64{"up": 0, "partial": 0, "checked_unix": float64(h.Checked.Unix())}
	r := Reading{h.Name, at.UTC(), values}
	switch h.Status {
	case "ok":
		values["up"] = 1
	case "partial":
		values["partial"] = 1
	default:
		return r
	}
	if stream {
		return r
	}
	values["candidates"] = float64(h.Candidates)
	values["filtered"] = float64(h.Filtered)
	values["published"] = float64(h.Published)
	values["suppressed"] = float64(h.Suppressed)
	values["unsupported"] = float64(h.Unsupported)
	values["diagnostic_closed"] = float64(h.DiagnosticClosed)
	if h.Status != "ok" {
		return r
	}
	for _, k := range []string{"logs", "sampled", "matched", "firing", "actionable", "confirmedCancellations"} {
		if v, ok := summary[k].(float64); ok && v >= 0 && !math.IsInf(v, 0) {
			values[k] = v
		}
	}
	return r
}

// SaveReadings commits one complete polling cycle. Publish only inserted
// samples to the live metrics plane, never replay history into alert rules.
func SaveReadings(ctx context.Context, state string, days int, now time.Time, batch []Reading, publish func(string, float64, time.Time)) error {
	if days < 1 || days > 90 || filepath.Base(state) != "collector.json" {
		return errors.New("invalid collector metric policy")
	}
	path := filepath.Join(filepath.Dir(state), "collector-metrics.sqlite")
	if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
		return errors.New("invalid metric archive")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS samples (at_ms INTEGER NOT NULL, metric TEXT NOT NULL, value REAL NOT NULL, PRIMARY KEY(at_ms,metric)) WITHOUT ROWID"); err != nil {
		return err
	}
	cutoff := now.UTC().AddDate(0, 0, -days).UnixMilli()
	if _, err = tx.ExecContext(ctx, "DELETE FROM samples WHERE at_ms < ?", cutoff); err != nil {
		return err
	}
	put, err := tx.PrepareContext(ctx, "INSERT INTO samples(at_ms,metric,value) VALUES(?,?,?) ON CONFLICT(at_ms,metric) DO NOTHING")
	if err != nil {
		return err
	}
	defer put.Close()
	type point struct {
		k string
		v float64
		t time.Time
	}
	var fresh []point
	for _, r := range batch {
		if r.At.UnixMilli() < cutoff || !id.MatchString(r.Source) {
			continue
		}
		for k, v := range r.Values {
			if !fieldName.MatchString(k) || math.IsNaN(v) || math.IsInf(v, 0) {
				return errors.New("invalid metric sample")
			}
			name := "collector." + r.Source + "." + k
			result, e := put.ExecContext(ctx, r.At.UnixMilli(), name, v)
			if e != nil {
				return e
			}
			n, e := result.RowsAffected()
			if e != nil {
				return e
			}
			if n == 1 {
				fresh = append(fresh, point{name, v, r.At})
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if publish != nil {
		for _, p := range fresh {
			publish(p.k, p.v, p.t)
		}
	}
	return nil
}
