package chatbridge

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"
)

// ProjectNotice contains only public routing metadata, never prompt text,
// commit messages, credentials, contact data or Feishu identifiers.
type ProjectNotice struct {
	System, Repository, Branch, Commit, Provider, Base string
	ProjectID                                          int
}
type ProjectDelivery struct {
	ProjectNotice
	Key      string
	OwnerID  int
	Attempts int
}

func (b *ChatBridge) EnableProjects() error {
	_, err := b.db.Exec(`
 CREATE TABLE IF NOT EXISTS project_versions(source TEXT PRIMARY KEY,version TEXT NOT NULL,sequence INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS project_outbox(id TEXT PRIMARY KEY,data BLOB NOT NULL,owner INTEGER NOT NULL,attempts INTEGER NOT NULL DEFAULT 0,due INTEGER NOT NULL,status TEXT NOT NULL,created INTEGER NOT NULL);
 CREATE INDEX IF NOT EXISTS pending_projects ON project_outbox(status,due);`)
	return err
}

// ObserveProject is called by a single observer. Network lookups happen
// outside any transaction. Compare the old version again before committing.
func (b *ChatBridge) ObserveProject(ctx context.Context, source, version string, notice ProjectNotice, owners func() ([]int, error)) (string, error) {
	if source == "" || version == "" || notice.ProjectID <= 0 {
		return "", errors.New("missing version or project")
	}
	source = key(b.cfg.Namespace, source)
	var old string
	var seq int64
	err := b.db.QueryRowContext(ctx, "SELECT version,sequence FROM project_versions WHERE source=?", source).Scan(&old, &seq)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = b.db.ExecContext(ctx, "INSERT OR IGNORE INTO project_versions VALUES(?,?,0)", source, version)
		return "baseline", err
	}
	if err != nil || old == version {
		return "", err
	}
	ids, err := owners()
	if err != nil {
		return "", err
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	status := "pending"
	if len(ids) == 0 {
		ids = []int{0}
		status = "no_owner"
	} else if ids[0] <= 0 {
		return "", errors.New("bad owner")
	}
	raw, err := json.Marshal(notice)
	if err != nil {
		return "", err
	}
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	r, err := tx.ExecContext(ctx, "UPDATE project_versions SET version=?,sequence=sequence+1 WHERE source=? AND version=? AND sequence=?", version, source, old, seq)
	if err != nil {
		return "", err
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return "", err
	}
	now := b.now().Unix()
	for _, id := range ids {
		k := "pn-" + key(source, version, strconv.FormatInt(seq, 10), strconv.Itoa(id))
		if _, err = tx.ExecContext(ctx, "INSERT INTO project_outbox(id,data,owner,due,status,created) VALUES(?,?,?,?,?,?)", k, raw, id, now, status, now); err != nil {
			return "", err
		}
	}
	return status, tx.Commit()
}

// DrainProjects rechecks current membership via the supplied send function.
// Delivery errors retain the same key. A removed owner is never replaced.
func (b *ChatBridge) DrainProjects(ctx context.Context, send func(context.Context, ProjectDelivery) string) error {
	now := b.now().Unix()
	if _, e := b.db.ExecContext(ctx, "DELETE FROM project_outbox WHERE status!='pending' AND created<?", now-30*86400); e != nil {
		return e
	}
	for i := 0; i < 100; i++ {
		var d ProjectDelivery
		var data []byte
		var created int64
		err := b.db.QueryRowContext(ctx, "SELECT id,data,owner,attempts,created FROM project_outbox WHERE status='pending' AND due<=? ORDER BY rowid LIMIT 1", now).Scan(&d.Key, &data, &d.OwnerID, &d.Attempts, &created)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err = json.Unmarshal(data, &d.ProjectNotice); err != nil {
			return err
		}
		status := "expired"
		if now-created < 86400 {
			call, cancel := context.WithTimeout(ctx, 35*time.Second)
			status = send(call, d)
			cancel()
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		switch status {
		case "sent", "revoked", "disabled", "expired":
		default:
			if d.Attempts >= 9 {
				status = "failed"
			} else {
				status = "pending"
			}
		}
		if _, err = b.db.ExecContext(ctx, "UPDATE project_outbox SET status=?,attempts=attempts+1,due=? WHERE id=?", status, now+int64(30<<min(d.Attempts, 6)), d.Key); err != nil {
			return err
		}
	}
	return nil
}
