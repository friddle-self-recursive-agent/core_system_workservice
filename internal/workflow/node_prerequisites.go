package workflow

import (
	"context"
	"fmt"
	"time"
)

const (
	EdgePrerequisiteCheck = "node-prerequisite-check"
	EdgePrerequisiteReady = "node-prerequisite-ready"
	EdgePrerequisiteError = "node-prerequisite-error"
)

// NodePrerequisiteRunner checks a node's initialization declaration before execution.
type NodePrerequisiteRunner interface {
	EnsureNodePrerequisites(context.Context, RunRecord, NodeView) error
}

func failNodeWithoutPrerequisiteDispatch(run *RunRecord, phase string) {
	histAppend(run, run.Phase, phase, EdgePrerequisiteError)
	run.History[len(run.History)-1].Note = "配置了前置要求的节点没有可用的派发通路"
	run.Phase, run.Status, run.SuspendWhy = phase, RunFailed, ""
}

func (r *RunLog) prepareNode(sp spawnReq) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	defer func() {
		if recover() != nil {
			r.finishNodePrerequisites(sp, fmt.Errorf("节点初始化执行器意外退出"))
		}
	}()
	var err error
	if r.opts.NodePrerequisites == nil {
		err = fmt.Errorf("节点初始化执行器未启用")
	} else {
		err = r.opts.NodePrerequisites.EnsureNodePrerequisites(ctx, sp.run, sp.node)
	}
	if r.finishNodePrerequisites(sp, err) {
		r.dispatchPreparedNode(sp)
	}
}

func (r *RunLog) beginNodePrerequisites(sp spawnReq) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(sp.run.Run)
	if idx < 0 || r.prerequisitesInFlight[sp.run.Run] {
		return false
	}
	run := &r.ring[idx]
	if run.Phase != sp.node.Phase || run.Status != RunSuspended || run.SuspendWhy != sp.run.SuspendWhy {
		return false
	}
	if r.prerequisitesInFlight == nil {
		r.prerequisitesInFlight = make(map[int64]bool)
	}
	r.prerequisitesInFlight[run.Run] = true
	histAppend(run, run.Phase, run.Phase, EdgePrerequisiteCheck)
	run.History[len(run.History)-1].Evidence = sp.kind
	if r.opts.Store != nil {
		persistAppend("节点前置检查", r.opts.Store.AppendRun(runToRow(*run)))
	}
	return true
}

func (r *RunLog) finishNodePrerequisites(sp spawnReq, checkErr error) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.prerequisitesInFlight, sp.run.Run)
	idx := r.indexOfRunLocked(sp.run.Run)
	if idx < 0 {
		return false
	}
	run := &r.ring[idx]
	if run.Phase != sp.node.Phase || run.Status != RunSuspended || run.SuspendWhy != sp.run.SuspendWhy {
		return false
	}
	if checkErr != nil {
		histAppend(run, run.Phase, run.Phase, EdgePrerequisiteError)
		run.History[len(run.History)-1].Note = truncateRunNote(checkErr.Error())
		run.Status = RunFailed
		run.SuspendWhy = ""
		r.notifyParentLocked(run)
	} else if run.operatorPaused {
		// The probe finished while paused. Leave the pending check in
		// history so a resume (also after restart) can recheck it.
		run.recoverOnResume = true
		return false
	} else {
		histAppend(run, run.Phase, run.Phase, EdgePrerequisiteReady)
	}
	if r.opts.Store != nil {
		persistAppend("节点前置检查结果", r.opts.Store.AppendRun(runToRow(*run)))
	}
	return checkErr == nil
}

func pendingPrerequisite(run RunRecord) string {
	for i := len(run.History) - 1; i >= 0; i-- {
		row := run.History[i]
		if row.To != run.Phase {
			continue
		}
		switch row.On {
		case EdgePrerequisiteCheck:
			return row.Evidence
		case EdgePrerequisiteReady, EdgePrerequisiteError:
			return ""
		}
		if row.From != row.To {
			break
		}
	}
	return ""
}

// RecoverNodePrerequisites checks again after a worker restart. The probe decides
// whether any work remains, including a repair interrupted after installation.
func (r *RunLog) RecoverNodePrerequisites() {
	for _, run := range r.State().Runs {
		if run.Status != RunSuspended || run.SuspendWhy == SuspendNodeExecute {
			continue
		}
		kind := pendingPrerequisite(run)
		if kind == "" {
			continue
		}
		for _, node := range run.Nodes {
			if node.Phase == run.Phase && node.PrerequisiteRef != "" {
				r.dispatchSpawnReq(spawnReq{kind: kind, run: run, node: node})
				break
			}
		}
	}
}
