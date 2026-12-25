package runtimestore

import (
	"slices"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sqlcompat"
)

// RemovedRuns returns the requested run IDs whose cleanup markers are still recorded.
func (s *SQLiteStore) RemovedRuns(ids []int64) ([]int64, error) {
	var removed []int64
	for batch := range slices.Chunk(ids, 256) {
		args := make([]any, len(batch))
		for i, id := range batch {
			args[i] = id
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")
		rows, err := s.db.Query("SELECT run FROM rt_removed_runs WHERE run IN ("+placeholders+")", args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			removed = append(removed, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return removed, nil
}

func (m *MemoryStore) RemovedRuns(ids []int64) ([]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var removed []int64
	for _, id := range ids {
		if m.removedRuns[id] {
			removed = append(removed, id)
		}
	}
	return removed, nil
}

// RunHighWater preserves the sequence after deleted runs leave no live rows.
func (s *SQLiteStore) RunHighWater() (int64, error) {
	var id int64
	err := s.db.QueryRow("SELECT COALESCE(MAX(run), 0) FROM rt_removed_runs").Scan(&id)
	return id, err
}

func (m *MemoryStore) RunHighWater() (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var high int64
	for id := range m.removedRuns {
		high = max(high, id)
	}
	return high, nil
}

// All cleanup routes retire exactly the IDs selected inside the transaction.
// Never derive process ownership from a workflow name or a session ID.
type purgeSelection struct {
	ids      []int64
	single   bool
	workflow string
	cutoff   time.Time
	active   map[int64]bool
}

func (p purgeSelection) selectRun(id int64, status string) (bool, error) {
	if p.active[id] {
		return false, nil
	}
	if !IsTerminalRunStatus(status) {
		if p.single || p.workflow != "" {
			return false, ErrHistoryInFlight
		}
		return false, nil
	}
	return true, nil
}

func runKeys(ids []int64) (string, []any) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return "run IN (" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")", args
}

func (s *SQLiteStore) purge(p purgeSelection) (HistoryPurge, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return HistoryPurge{}, err
	}
	defer tx.Rollback()
	var out HistoryPurge
	selectIDs := func(where string, args ...any) error {
		q := "SELECT run,status FROM rt_run_records WHERE " + where
		if s.backend == sqlcompat.MariaDB {
			q += " FOR UPDATE"
		}
		rows, err := tx.Query(q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var status string
			if err := rows.Scan(&id, &status); err != nil {
				return err
			}
			keep, err := p.selectRun(id, status)
			if err != nil {
				return err
			}
			if keep {
				out.RunIDs = append(out.RunIDs, id)
			}
		}
		return rows.Err()
	}
	switch {
	case p.workflow != "":
		err = selectIDs("workflow = ?", p.workflow)
	case !p.cutoff.IsZero():
		err = selectIDs("status IN ("+TerminalStatusSQLList()+") AND started_at <> '' AND started_at < ?", p.cutoff.UTC().Format(time.RFC3339Nano))
	default:
		for batch := range slices.Chunk(idsUnique(p.ids), 256) {
			keys, args := runKeys(batch)
			if err = selectIDs(keys, args...); err != nil {
				break
			}
		}
	}
	if err != nil {
		return HistoryPurge{}, err
	}
	del := func(table, where string, n *int, args ...any) error {
		res, err := tx.Exec("DELETE FROM "+table+" WHERE "+where, args...)
		if err != nil {
			return err
		}
		count, err := res.RowsAffected()
		*n += int(count)
		return err
	}
	for batch := range slices.Chunk(out.RunIDs, 256) {
		where, args := runKeys(batch)
		if _, err = tx.Exec("INSERT OR IGNORE INTO rt_removed_runs (run) SELECT run FROM rt_run_records WHERE "+where, args...); err != nil {
			return HistoryPurge{}, err
		}
		for _, table := range []string{"rt_agentcli_spawns", "rt_service_spawns"} {
			if err = del(table, where, &out.Spawns, args...); err != nil {
				return HistoryPurge{}, err
			}
		}
		if err = del("rt_run_records", where, &out.Runs, args...); err != nil {
			return HistoryPurge{}, err
		}
	}
	if p.workflow != "" {
		// Historical workflows can also have orphaned projections from older builds.
		for _, table := range []string{"rt_agentcli_spawns", "rt_service_spawns"} {
			if err = del(table, "workflow = ? AND run NOT IN (SELECT run FROM rt_run_records)", &out.Spawns, p.workflow); err != nil {
				return HistoryPurge{}, err
			}
		}
		if err = del("rt_dispatch_records", "workflow = ?", &out.Dispatches, p.workflow); err != nil {
			return HistoryPurge{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return HistoryPurge{}, err
	}
	return out, nil
}

func idsUnique(ids []int64) []int64 {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (m *MemoryStore) purge(p purgeSelection) (HistoryPurge, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out HistoryPurge
	selected := make(map[int64]bool, len(p.ids))
	for _, id := range p.ids {
		selected[id] = true
	}
	retired := map[int64]bool{}
	live := map[int64]bool{}
	for _, row := range m.runs {
		live[row.Run] = true
		switch {
		case p.workflow != "":
			if row.Workflow != p.workflow {
				continue
			}
		case !p.cutoff.IsZero():
			start, err := time.Parse(time.RFC3339Nano, row.StartedAt)
			if err != nil || !start.Before(p.cutoff) {
				continue
			}
		default:
			if !selected[row.Run] {
				continue
			}
		}
		ok, err := p.selectRun(row.Run, row.Status)
		if err != nil {
			return HistoryPurge{}, err
		}
		if ok {
			retired[row.Run] = true
			out.RunIDs = append(out.RunIDs, row.Run)
		}
	}
	if m.removedRuns == nil {
		m.removedRuns = map[int64]bool{}
	}
	for id := range retired {
		m.removedRuns[id] = true
	}
	m.runs = slices.DeleteFunc(m.runs, func(r RunRow) bool { return retired[r.Run] })
	out.Runs = len(retired)
	drop := func(run int64, w string) bool {
		return retired[run] || p.workflow != "" && w == p.workflow && !live[run]
	}
	n := len(m.spawns) + len(m.cliSpawns)
	m.spawns = slices.DeleteFunc(m.spawns, func(r ServiceSpawnRow) bool { return drop(r.Run, r.Workflow) })
	m.cliSpawns = slices.DeleteFunc(m.cliSpawns, func(r AgentCLISpawnRow) bool { return drop(r.Run, r.Workflow) })
	out.Spawns = n - len(m.spawns) - len(m.cliSpawns)
	if p.workflow != "" {
		n := len(m.dispatch)
		m.dispatch = slices.DeleteFunc(m.dispatch, func(r DispatchRow) bool { return r.Workflow == p.workflow })
		out.Dispatches = n - len(m.dispatch)
	}
	return out, nil
}

func (s *SQLiteStore) DeleteWorkflowHistory(name string) (HistoryPurge, error) {
	if s == nil || name == "" {
		return HistoryPurge{}, nil
	}
	return s.purge(purgeSelection{workflow: name})
}
func (s *SQLiteStore) DeleteRun(id int64) (HistoryPurge, error) {
	if s == nil || id <= 0 {
		return HistoryPurge{}, nil
	}
	return s.purge(purgeSelection{ids: []int64{id}, single: true})
}
func (s *SQLiteStore) DeleteEndedRuns(ids []int64) ([]int64, error) {
	out, err := s.purge(purgeSelection{ids: ids})
	return out.RunIDs, err
}
func (s *SQLiteStore) DeleteExpiredRuns(cutoff time.Time, active map[int64]bool) ([]int64, error) {
	out, err := s.purge(purgeSelection{cutoff: cutoff, active: active})
	return out.RunIDs, err
}
func (s *SQLiteStore) PurgeTerminalRuns(cutoff time.Time) (int, error) {
	ids, err := s.DeleteExpiredRuns(cutoff, nil)
	return len(ids), err
}

func (s *MemoryStore) DeleteWorkflowHistory(name string) (HistoryPurge, error) {
	if s == nil || name == "" {
		return HistoryPurge{}, nil
	}
	return s.purge(purgeSelection{workflow: name})
}
func (s *MemoryStore) DeleteRun(id int64) (HistoryPurge, error) {
	if s == nil || id <= 0 {
		return HistoryPurge{}, nil
	}
	return s.purge(purgeSelection{ids: []int64{id}, single: true})
}
func (s *MemoryStore) DeleteEndedRuns(ids []int64) ([]int64, error) {
	out, err := s.purge(purgeSelection{ids: ids})
	return out.RunIDs, err
}
func (s *MemoryStore) DeleteExpiredRuns(cutoff time.Time, active map[int64]bool) ([]int64, error) {
	out, err := s.purge(purgeSelection{cutoff: cutoff, active: active})
	return out.RunIDs, err
}
func (s *MemoryStore) PurgeTerminalRuns(cutoff time.Time) (int, error) {
	ids, err := s.DeleteExpiredRuns(cutoff, nil)
	return len(ids), err
}
