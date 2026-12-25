package workflow

import (
	"fmt"
	"slices"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
)

// Commit before dropping references. Never call the bridge while holding
// RunLog.mu: a canceled worker may be delivering a session notice.
func (r *RunLog) cleanRuns(commit func() (runtimestore.HistoryPurge, error)) (runtimestore.HistoryPurge, error) {
	r.mu.Lock()
	out, err := commit()
	if err != nil || len(out.RunIDs) == 0 {
		r.mu.Unlock()
		return out, err
	}
	removed := make(map[int64]bool, len(out.RunIDs))
	for _, id := range out.RunIDs {
		removed[id] = true
		delete(r.prerequisitesInFlight, id)
		delete(r.circuitSeen, id)
		delete(r.grantOutcomeSeen, id)
		delete(r.runBatchSeen, id)
		delete(r.deliverySeen, id)
		delete(r.selfApproveInFlight, id)
		delete(r.approvalNotified, id)
	}
	r.ring = slices.DeleteFunc(r.ring, func(run RunRecord) bool { return removed[run.Run] })
	notify := r.opts.RunsRemoved
	r.mu.Unlock()
	if notify != nil {
		notify(removed)
	}
	return out, nil
}

func (r *RunLog) DeleteRunChecked(id int64) (runtimestore.HistoryPurge, error) {
	if r == nil || id <= 0 {
		return runtimestore.HistoryPurge{}, nil
	}
	return r.cleanRuns(func() (runtimestore.HistoryPurge, error) {
		var out runtimestore.HistoryPurge
		if i := r.indexOfRunLocked(id); i >= 0 {
			if !IsTerminalRunStatus(r.ring[i].Status) {
				return out, runtimestore.ErrHistoryInFlight
			}
			out.Runs = 1
			out.RunIDs = []int64{id}
		}
		if r.opts.Store != nil {
			stored, err := r.opts.Store.DeleteRun(id)
			if err != nil || stored.Runs > 0 {
				return stored, err
			}
		}
		return out, nil
	})
}

// DeleteRun retains the legacy count-only interface for local callers.
func (r *RunLog) DeleteRun(id int64) runtimestore.HistoryPurge {
	out, _ := r.DeleteRunChecked(id)
	return out
}

func (r *RunLog) PurgeWorkflowHistory(workflow string, through int64) (runtimestore.HistoryPurge, error) {
	if r == nil || workflow == "" {
		return runtimestore.HistoryPurge{}, fmt.Errorf("工作流名称不能为空")
	}
	return r.cleanRuns(func() (runtimestore.HistoryPurge, error) {
		var out runtimestore.HistoryPurge
		var ids []int64
		for _, run := range r.ring {
			if run.Workflow != workflow {
				continue
			}
			if !IsTerminalRunStatus(run.Status) {
				return out, runtimestore.ErrHistoryInFlight
			}
			if through > 0 && run.Run > through {
				return out, runtimestore.ErrHistoryChanged
			}
			ids = append(ids, run.Run)
		}
		if r.opts.Store != nil {
			var err error
			out, err = r.opts.Store.DeleteWorkflowHistory(workflow)
			if err != nil {
				return runtimestore.HistoryPurge{}, err
			}
		}
		out.RunIDs = append(out.RunIDs, ids...)
		slices.Sort(out.RunIDs)
		out.RunIDs = slices.Compact(out.RunIDs)
		out.Runs = max(out.Runs, len(out.RunIDs))
		return out, nil
	})
}

// DeleteEndedRunRecords only releases the subset actually deleted by the store.
func (r *RunLog) DeleteEndedRunRecords(ids []int64) (int, error) {
	out, err := r.cleanRuns(func() (runtimestore.HistoryPurge, error) {
		var out runtimestore.HistoryPurge
		selected := make(map[int64]bool, len(ids))
		for _, id := range ids {
			if id > 0 {
				selected[id] = true
			}
		}
		for _, run := range r.ring {
			if selected[run.Run] {
				if !IsTerminalRunStatus(run.Status) {
					return out, runtimestore.ErrHistoryChanged
				}
				out.RunIDs = append(out.RunIDs, run.Run)
			}
		}
		if len(selected) != len(ids) {
			return out, runtimestore.ErrHistoryChanged
		}
		if r.opts.Store != nil {
			store, ok := r.opts.Store.(interface {
				DeleteEndedRuns([]int64) ([]int64, error)
			})
			if !ok {
				return out, fmt.Errorf("运行存储不支持空间清理")
			}
			var err error
			out.RunIDs, err = store.DeleteEndedRuns(ids)
			if err != nil {
				return runtimestore.HistoryPurge{}, err
			}
		}
		out.Runs = len(out.RunIDs)
		return out, nil
	})
	return out.Runs, err
}

func (r *RunLog) ArchiveTerminalRuns(olderThan time.Duration) (int, error) {
	if olderThan <= 0 {
		return 0, nil
	}
	cutoff := time.Now().Add(-olderThan)
	out, err := r.cleanRuns(func() (runtimestore.HistoryPurge, error) {
		var out runtimestore.HistoryPurge
		active := map[int64]bool{}
		for _, run := range r.ring {
			if !IsTerminalRunStatus(run.Status) {
				active[run.Run] = true
			}
		}
		if r.opts.Store == nil {
			return out, nil
		}
		store, ok := r.opts.Store.(interface {
			DeleteExpiredRuns(time.Time, map[int64]bool) ([]int64, error)
		})
		if !ok {
			return out, fmt.Errorf("运行存储不支持按编号释放过期任务")
		}
		ids, err := store.DeleteExpiredRuns(cutoff, active)
		return runtimestore.HistoryPurge{RunIDs: ids, Runs: len(ids)}, err
	})
	return out.Runs, err
}

func (s *AgentCLISpawnLog) ForgetRuns(ids map[int64]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ring = slices.DeleteFunc(s.ring, func(row AgentCLISpawnRecord) bool { return ids[row.Run] })
}
func (s *ServiceSpawnLog) ForgetRuns(ids map[int64]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ring = slices.DeleteFunc(s.ring, func(row ServiceSpawnRecord) bool { return ids[row.Run] })
}
