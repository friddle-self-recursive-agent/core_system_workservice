package runtimestore

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
)

// RunWorkspace stores only routing metadata and an opaque handle. Never persist
// the launch envelope, secrets, a remote PID or a user-supplied filesystem path.
type RunWorkspace struct {
	Run                     int64
	Target, Handle, Binding string
}

type WorkspaceStore interface {
	ReserveWorkspace(run int64, target, binding string) (RunWorkspace, error)
	RetiredWorkspaces() ([]RunWorkspace, error)
	AcknowledgeWorkspace(RunWorkspace) error
}

func newWorkspace(run int64, target, binding string) (RunWorkspace, error) {
	if run <= 0 || target == "" || len(target) > 64 || binding == "" {
		return RunWorkspace{}, errors.New("invalid workspace binding")
	}
	var key [12]byte
	if _, err := rand.Read(key[:]); err != nil {
		return RunWorkspace{}, err
	}
	return RunWorkspace{run, target, hex.EncodeToString(key[:]), binding}, nil
}

// Reserve before dispatch. A removed run cannot acquire another workspace,
// even if an agent retries after the row has disappeared from the run log.
func (s *SQLiteStore) ReserveWorkspace(run int64, target, binding string) (RunWorkspace, error) {
	w, err := newWorkspace(run, target, binding)
	if err != nil {
		return RunWorkspace{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return RunWorkspace{}, err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`INSERT OR IGNORE INTO rt_run_workspaces (run,target,handle,binding)
        SELECT ?,?,?,? WHERE NOT EXISTS (SELECT 1 FROM rt_removed_runs WHERE run=?)`, run, target, w.Handle, binding, run)
	if err != nil {
		return RunWorkspace{}, err
	}
	err = tx.QueryRow(`SELECT handle FROM rt_run_workspaces WHERE run=? AND target=? AND binding=?
        AND NOT EXISTS (SELECT 1 FROM rt_removed_runs WHERE run=?)`, run, target, binding, run).Scan(&w.Handle)
	if err != nil {
		return RunWorkspace{}, err
	}
	return w, tx.Commit()
}

func (s *SQLiteStore) RetiredWorkspaces() ([]RunWorkspace, error) {
	rows, err := s.db.Query(`SELECT w.run,w.target,w.handle,w.binding FROM rt_run_workspaces w
        JOIN rt_removed_runs d ON d.run=w.run ORDER BY w.run`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RunWorkspace
	for rows.Next() {
		var w RunWorkspace
		if err := rows.Scan(&w.Run, &w.Target, &w.Handle, &w.Binding); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) AcknowledgeWorkspace(w RunWorkspace) error {
	_, err := s.db.Exec(`DELETE FROM rt_run_workspaces WHERE run=? AND target=? AND handle=?
        AND EXISTS (SELECT 1 FROM rt_removed_runs WHERE run=?)`, w.Run, w.Target, w.Handle, w.Run)
	return err
}

func (m *MemoryStore) ReserveWorkspace(run int64, target, binding string) (RunWorkspace, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.removedRuns[run] {
		return RunWorkspace{}, ErrRunRemoved
	}
	if m.workspaces == nil {
		m.workspaces = map[string]RunWorkspace{}
	}
	for _, w := range m.workspaces {
		if w.Run == run && w.Target == target {
			if w.Binding != binding {
				return RunWorkspace{}, errors.New("workspace binding changed")
			}
			return w, nil
		}
	}
	w, err := newWorkspace(run, target, binding)
	if err == nil {
		m.workspaces[w.Handle] = w
	}
	return w, err
}

func (m *MemoryStore) RetiredWorkspaces() ([]RunWorkspace, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []RunWorkspace
	for _, w := range m.workspaces {
		if m.removedRuns[w.Run] {
			out = append(out, w)
		}
	}
	return out, nil
}

func (m *MemoryStore) AcknowledgeWorkspace(w RunWorkspace) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.removedRuns[w.Run] && m.workspaces[w.Handle] == w {
		delete(m.workspaces, w.Handle)
	}
	return nil
}
