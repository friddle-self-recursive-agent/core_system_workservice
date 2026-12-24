package nodeexecute

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	_ "modernc.org/sqlite"
)

// IssueRules is an optional, instance-defined policy. Never treat an issue
// number, title or error class alone as proof of an unchanged issue.
type IssueRules struct {
	RetryAfter     string    `json:"retryAfter,omitempty"`
	Title          string    `json:"title,omitempty"`
	Body           string    `json:"body,omitempty"`
	ReviewedBefore time.Time `json:"reviewedBefore,omitempty"`
}
type IssueAttempt struct {
	Repository string    `json:"repository"`
	Key        string    `json:"key"`
	Started    time.Time `json:"started"`
	Active     bool      `json:"active"`
}
type IssueCheck struct {
	Repository string            `json:"repository"`
	Now        time.Time         `json:"now"`
	Issues     []json.RawMessage `json:"issues"`
	Attempts   []IssueAttempt    `json:"attempts"`
	Rules      IssueRules        `json:"rules"`
}
type IssueResult struct {
	Decision string            `json:"decision"`
	Keep     []int             `json:"keep"`
	Held     map[string]string `json:"held,omitempty"`
}

// CheckIssues is shared by the timer preflight and the simulation node. Only
// immutable revision metadata is compared. No input SQL or filesystem paths.
func CheckIssues(ctx context.Context, in IssueCheck) (IssueResult, error) {
	out := IssueResult{Decision: "defer", Held: map[string]string{}}
	if in.Repository == "" || in.Now.IsZero() {
		return out, fmt.Errorf("issue check requires repository and now")
	}
	var title, body *regexp.Regexp
	var err error
	if in.Rules.Title != "" || in.Rules.Body != "" || !in.Rules.ReviewedBefore.IsZero() {
		if in.Rules.Title == "" || in.Rules.Body == "" || in.Rules.ReviewedBefore.IsZero() || in.Rules.ReviewedBefore.After(in.Now) {
			return out, fmt.Errorf("reviewed issues require title, body and a past reviewedBefore")
		}
		if title, err = regexp.Compile("^(?:" + in.Rules.Title + ")$"); err != nil {
			return out, err
		}
		if body, err = regexp.Compile("^(?:" + in.Rules.Body + ")$"); err != nil {
			return out, err
		}
	}
	var retry time.Duration
	if in.Rules.RetryAfter != "" {
		retry, err = time.ParseDuration(in.Rules.RetryAfter)
		if err != nil || retry <= 0 {
			return out, fmt.Errorf("invalid issue retryAfter")
		}
	}
	// One file per invocation. Only keys, timestamps and verdict flags cross
	// into SQLite. Keep all timestamps in fixed-width UTC for exact ordering.
	dir, err := os.MkdirTemp("", "issue-rules-*")
	if err != nil {
		return out, err
	}
	defer os.RemoveAll(dir)
	db, err := sql.Open("sqlite", filepath.Join(dir, "attempts.sqlite"))
	if err != nil {
		return out, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	for _, ddl := range []string{
		"CREATE TABLE candidates (pos INTEGER PRIMARY KEY, issue TEXT UNIQUE, updated TEXT, reviewed INTEGER)",
		"CREATE TABLE attempts (issue TEXT, started TEXT, active INTEGER)",
	} {
		if _, err = tx.ExecContext(ctx, ddl); err != nil {
			return out, err
		}
	}
	stamp := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000000000Z") }
	insert, err := tx.PrepareContext(ctx, "INSERT INTO attempts VALUES (?,?,?)")
	if err != nil {
		return out, err
	}
	defer insert.Close()
	for _, a := range in.Attempts {
		if a.Repository != in.Repository {
			continue
		}
		var started any
		if !a.Started.IsZero() && !a.Started.After(in.Now) {
			started = stamp(a.Started)
		}
		if _, err = insert.ExecContext(ctx, a.Key, started, a.Active); err != nil {
			return out, err
		}
	}
	seen := map[string]bool{}
	for i, raw := range in.Issues {
		var it struct {
			Key     string `json:"key"`
			Title   string `json:"title"`
			Body    string `json:"body"`
			Updated string `json:"updated_at"`
		}
		if err := json.Unmarshal(raw, &it); err != nil || it.Key == "" || seen[it.Key] {
			return out, fmt.Errorf("invalid or duplicate issue key at index %d", i)
		}
		seen[it.Key] = true
		updated, _ := time.Parse(time.RFC3339, it.Updated)
		reviewed := !updated.IsZero() && title != nil && updated.Before(in.Rules.ReviewedBefore) && title.MatchString(it.Title) && body.MatchString(it.Body)
		var revision any
		if !updated.IsZero() {
			revision = stamp(updated)
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO candidates VALUES (?,?,?,?)", i, it.Key, revision, reviewed); err != nil {
			return out, err
		}
	}
	rows, err := tx.QueryContext(ctx, `WITH history AS (
		SELECT issue, MAX(active) AS busy, MAX(started) AS last FROM attempts GROUP BY issue
	)
	SELECT pos, issue, CASE
		WHEN busy THEN 'in-flight'
		WHEN reviewed THEN 'reviewed-template'
		WHEN updated < last AND last > ? THEN 'unchanged-cooldown'
		ELSE '' END
	FROM candidates LEFT JOIN history USING(issue) ORDER BY pos`, stamp(in.Now.Add(-retry)))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var i int
		var key, reason string
		if err = rows.Scan(&i, &key, &reason); err != nil {
			return out, err
		}
		if reason != "" {
			out.Held[key] = reason
			continue
		}
		out.Keep = append(out.Keep, i)
		out.Decision = "review"
	}
	return out, rows.Err()
}

// SimulateIssueRules stages just the supplied attempt ledger in an isolated
// short-lived SQLite file. It cannot open a caller-selected file, execute
// scripts, mutate the live ledger, dispatch agents or contact a provider.
func SimulateIssueRules(ctx context.Context, _ string, raw json.RawMessage) (json.RawMessage, error) {
	var in IssueCheck
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	result, err := CheckIssues(ctx, in)
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		IssueResult
		Sandbox map[string]string `json:"sandbox"`
	}{result, map[string]string{"fileRef": "file:attempts.sqlite", "address": "sqlite:///attempts.sqlite", "lifetime": "simulation"}})
}
