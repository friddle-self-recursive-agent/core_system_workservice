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
func CheckIssues(in IssueCheck) (IssueResult, error) {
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
		reason := ""
		if !updated.IsZero() && title != nil && updated.Before(in.Rules.ReviewedBefore) && title.MatchString(it.Title) && body.MatchString(it.Body) {
			reason = "reviewed-template"
		}
		for _, a := range in.Attempts {
			if a.Repository != in.Repository || a.Key != it.Key {
				continue
			}
			if a.Active {
				reason = "in-flight"
				break
			}
			if reason == "" && !updated.IsZero() && updated.Before(a.Started) && !a.Started.After(in.Now) && in.Now.Sub(a.Started) < retry {
				reason = "unchanged-cooldown"
			}
		}
		if reason != "" {
			out.Held[it.Key] = reason
			continue
		}
		out.Keep = append(out.Keep, i)
		out.Decision = "review"
	}
	return out, nil
}

// SimulateIssueRules stages just the supplied attempt ledger in an isolated
// short-lived SQLite file. It cannot open a caller-selected file, execute
// scripts, mutate the live ledger, dispatch agents or contact a provider.
func SimulateIssueRules(ctx context.Context, _ string, raw json.RawMessage) (json.RawMessage, error) {
	var in IssueCheck
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "issue-rules-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	db, err := sql.Open("sqlite", filepath.Join(dir, "attempts.sqlite"))
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, "CREATE TABLE attempts (repo TEXT, issue TEXT, started TEXT, active INTEGER)"); err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, a := range in.Attempts {
		if _, err = tx.ExecContext(ctx, "INSERT INTO attempts VALUES (?,?,?,?)", a.Repository, a.Key, a.Started.UTC().Format(time.RFC3339Nano), a.Active); err != nil {
			return nil, err
		}
	}
	rows, err := tx.QueryContext(ctx, "SELECT issue,started,active FROM attempts WHERE repo=?", in.Repository)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	in.Attempts = nil
	for rows.Next() {
		var a IssueAttempt
		var at string
		a.Repository = in.Repository
		if err = rows.Scan(&a.Key, &at, &a.Active); err != nil {
			return nil, err
		}
		if a.Started, err = time.Parse(time.RFC3339Nano, at); err != nil {
			return nil, err
		}
		in.Attempts = append(in.Attempts, a)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	result, err := CheckIssues(in)
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		IssueResult
		Sandbox map[string]string `json:"sandbox"`
	}{result, map[string]string{"fileRef": "file:attempts.sqlite", "address": "sqlite:///attempts.sqlite", "lifetime": "simulation"}})
}
