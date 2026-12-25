package opslog

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventscope"
)

type EventPageQuery struct {
	Match func(string, string) bool
	EventQuery
	Source string
	Scope  string
	Object string
	Search string
	Sort   string
	After  EventPosition
}

// EventPosition is a unique key even when archive rows share a timestamp or event ID.
type EventPosition struct {
	Rank int
	Time time.Time
	Row  int64
}

type EventPageRow struct {
	EventLog
	Position EventPosition
}

// QueryEventPage seeks through the archive in its display order. The scan uses
// bounded batches and keeps just one page plus the row needed to detect more.
func (s *SQLiteStore) QueryEventPage(ctx context.Context, q EventPageQuery) ([]EventPageRow, bool, error) {
	q.Limit = min(max(q.Limit, 1), MaxEventLimit)
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	page := make([]EventPageRow, 0, q.Limit+1)
	after := q.After
	for {
		query, args := eventPageSQL(q, after)
		rows, err := s.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, false, fmt.Errorf("opslog: list event archive: %w", err)
		}
		scanned, more, err := scanEventPage(rows, q, &page, &after)
		if err != nil {
			return nil, false, err
		}
		if more {
			return page[:q.Limit], true, nil
		}
		if scanned < eventPageBatchSize {
			return page, false, nil
		}
	}
}

const eventPageBatchSize = 64

func eventPageSQL(q EventPageQuery, after EventPosition) (string, []any) {
	// Archive timestamps are UTC RFC3339Nano. Removing the suffix makes
	// second-aligned timestamps sort before fractional timestamps.
	const stampKey = "REPLACE(ts, 'Z', '')"
	rank := "0"
	query := "SELECT rowid, ts, event_id, type, source, involved, dedup_key, severity, routed_to, scope, run, note"
	if q.Sort == "level" {
		rank = "CASE WHEN LOWER(severity) IN ('critical', 'error', 'fatal') THEN 0 ELSE 1 END"
	}
	query += ", " + rank + " FROM event_log WHERE 1=1"
	var args []any
	for _, filter := range []struct{ column, value string }{
		{"type", q.Type}, {"source", q.Source}, {"severity", q.Level}, {"involved", q.Involved},
	} {
		if filter.value != "" {
			query += " AND " + filter.column + " = ?"
			args = append(args, filter.value)
		}
	}
	if q.Scope != "" {
		query += " AND (scope = ? OR scope = '')"
		args = append(args, q.Scope)
	}
	if !q.Since.IsZero() {
		query += " AND " + stampKey + " >= ?"
		args = append(args, eventTimeKey(q.Since))
	}
	if !q.Until.IsZero() {
		query += " AND " + stampKey + " < ?"
		args = append(args, eventTimeKey(q.Until))
	}
	order, compare := " DESC", "<"
	if q.Sort == "time-asc" {
		order, compare = " ASC", ">"
	}
	if after.Row > 0 {
		key := eventTimeKey(after.Time)
		if q.Sort == "level" {
			query += " AND (" + rank + " > ? OR (" + rank + " = ? AND ("
			args = append(args, after.Rank, after.Rank)
		} else {
			query += " AND ("
		}
		query += stampKey + " " + compare + " ? OR (" + stampKey + " = ? AND rowid " + compare + " ?))"
		args = append(args, key, key, after.Row)
		if q.Sort == "level" {
			query += "))"
		}
	}
	query += " ORDER BY "
	if q.Sort == "level" {
		query += rank + " ASC, "
	}
	query += stampKey + order + ", rowid" + order + " LIMIT ?"
	return query, append(args, eventPageBatchSize)
}

func eventTimeKey(t time.Time) string {
	return strings.TrimSuffix(t.UTC().Format(time.RFC3339Nano), "Z")
}

func scanEventPage(rows *sql.Rows, q EventPageQuery, page *[]EventPageRow, after *EventPosition) (int, bool, error) {
	defer rows.Close()
	scanned := 0
	for rows.Next() {
		var r EventPageRow
		var ts string
		if err := rows.Scan(&r.Position.Row, &ts, &r.EventID, &r.Type, &r.Source, &r.Involved, &r.DedupKey,
			&r.Severity, &r.RoutedTo, &r.Scope, &r.Run, &r.Note, &r.Position.Rank); err != nil {
			return scanned, false, fmt.Errorf("opslog: scan event archive: %w", err)
		}
		t, err := time.Parse(time.RFC3339Nano, ts)
		if err != nil {
			return scanned, false, fmt.Errorf("opslog: parse event archive timestamp: %w", err)
		}
		r.Ts, r.Position.Time = t, t
		*after = r.Position
		scanned++
		if r.Scope == "" {
			r.Scope = eventscope.FromInvolved(r.Involved)
		}
		if !matchesEventPage(q, r.EventLog) {
			continue
		}
		*page = append(*page, r)
		if len(*page) > q.Limit {
			return scanned, true, nil
		}
	}
	return scanned, false, rows.Err()
}

func matchesEventPage(q EventPageQuery, r EventLog) bool {
	if (!q.ShowInfra && q.HiddenTypes[r.Type]) ||
		(q.Type != "" && r.Type != q.Type) ||
		(q.Source != "" && r.Source != q.Source) ||
		(q.Level != "" && r.Severity != q.Level) ||
		(q.Scope != "" && r.Scope != q.Scope) ||
		(q.Involved != "" && r.Involved != q.Involved) {
		return false
	}
	if q.Match != nil && !q.Match(r.Scope, r.Involved) {
		return false
	}
	if q.Object != "" && !strings.Contains(strings.ToLower(r.Involved), strings.ToLower(q.Object)) {
		return false
	}
	fields := r.Type + " " + r.Involved + " " + r.Note
	return q.Search == "" || strings.Contains(strings.ToLower(fields), strings.ToLower(q.Search))
}
