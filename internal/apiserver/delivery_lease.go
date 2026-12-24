package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sysref"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// One durable CAS key for each canonical repository, including across controller
// restarts. Hold it through verification so another unit cannot replace the candidate.
func (l *systemLifecycle) reserveDelivery(ctx context.Context, r repository.Repository, p lc.Plan, index int) (string, error) {
	a := p.Assignment(index)
	if a == nil {
		return "", nil
	}
	key := "repo-" + lc.Hash(a.Unit.Repo)
	old, err := r.Get(ctx, schemelib.KindDeliveryLease, "global", key)
	var rv int64
	if err == nil {
		rv = old.ResourceVersion
		v, err := sysref.Fields(old.Content)
		if err != nil {
			return "", err
		}
		holder, _ := v[schemelib.DeliveryLeaseFieldPlan].(string)
		unit, _ := v[schemelib.DeliveryLeaseFieldUnit].(string)
		if holder == p.Receipt && unit == a.Unit.Name {
			return "", nil
		}
		parts := strings.Split(holder, "/")
		if len(parts) != 3 || parts[0] != schemelib.KindChangePlan || unit == "" || v[schemelib.DeliveryLeaseFieldRepo] != a.Unit.Repo {
			return "", fmt.Errorf("仓库占用记录无效")
		}
		obj, err := r.Get(ctx, parts[0], parts[1], parts[2])
		if err != nil {
			return "", err
		}
		prior, err := lc.ReadPlan(obj)
		if err != nil {
			return "", err
		}
		if !unitReleased(prior, unit) && !l.retiredDelivery(ctx, r, prior, unit) {
			return holder + " · " + unit, nil
		}
	} else if !errors.Is(err, repository.ErrNotFound) {
		return "", err
	}
	lease := lc.Body(schemelib.KindDeliveryLease, "global", key, schemelib.DeliveryLeaseSpec{Repo: a.Unit.Repo, Unit: a.Unit.Name, Plan: p.Receipt}, nil, rv)
	_, _, err = r.Write(ctx, lease, "system-channel", p.Receipt)
	return "", err
}
func unitReleased(p lc.Plan, unit string) bool {
	done := false
	for _, s := range p.Stages {
		if s.Unit != unit {
			continue
		}
		if s.Claimed() || s.Uncertain {
			return false
		}
		if s.Kind == schemelib.StageKindVerification && s.State == schemelib.StageStateSucceeded {
			done = true
		}
	}
	return done || p.Phase == schemelib.ChangePhaseSuperseded || p.Phase == schemelib.ChangePhaseFailed
}

// Reattach a lost dispatch acknowledgement only when the persisted unit,
// plan and dedup key all match. A missing run is never a reason to spawn.
func (l *systemLifecycle) dispatchedStage(p lc.Plan, index int) (int64, error) {
	s := p.Stages[index]
	key := fmt.Sprintf("change:%s:%d:%d", p.Digest, index, s.Run)
	matches := func(row workflow.RunRecord) bool {
		if row.Involved != p.Receipt || row.DedupKey != key || row.ParentRun != 0 || s.Workflow != "Workflow/"+row.WorkflowScope+"/"+row.Workflow {
			return false
		}
		if s.Unit == "" {
			b, ok := p.Delivery.Binding(s.Workflow, s.Kind)
			return ok && row.PlanInputs != nil && lc.Hash(row.PlanInputs) == lc.Hash(b)
		}
		return row.Delivery != nil && row.Delivery.Digest == p.Delivery.Digest && row.Delivery.Unit.Name == s.Unit && row.Delivery.Stage == s.Kind
	}
	if l.runs != nil {
		for _, row := range l.runs.State().Runs {
			if matches(row) {
				return row.Run, nil
			}
		}
	}
	if archive, ok := l.o.runStore.(RunQueryStore); ok {
		rows, err := archive.ListRunsQuery(runtimestore.RunQuery{Involved: p.Receipt, Q: key})
		if err != nil {
			return 0, err
		}
		for _, r := range rows {
			if matches(runRecordFromStoreRow(r)) {
				return r.Run, nil
			}
		}
	}
	return 0, nil
}

func verifiedDeliveryStage(row workflow.RunRecord, plan string, a *delivery.Assignment) bool {
	if row.Involved != plan || row.Worker == nil || row.Delivery == nil || row.Delivery.Unit.Name != a.Unit.Name || row.Delivery.Stage != a.Stage || row.Delivery.Digest != a.Digest {
		return false
	}
	for _, art := range row.NodeArtifacts {
		if art.Kind != schemelib.ArtifactKindAgentSessionReceipt {
			continue
		}
		var r struct {
			Status, Decision, SessionID, Attempt string
			WriteSet                             *delivery.WriteSet
			Worker                               *workflow.WorkerReport
		}
		if json.Unmarshal([]byte(art.Summary), &r) != nil || r.Status != "completed" || r.Decision == "blocked" || r.SessionID == "" {
			continue
		}
		w := r.Worker
		if w == nil || w.Run != row.Run || w.Plan != plan || w.Node != art.Node || w.Node != row.Worker.Node ||
			r.Attempt == "" || w.Attempt != r.Attempt || w.Attempt != row.Worker.Attempt || w.Session != "" && w.Session != r.SessionID {
			continue
		}
		if w.Process == "exited" && w.WorkspaceLock == "released" && a.ValidateWriteSet(r.WriteSet) == nil {
			return true
		}
	}
	return false
}

// A disabled or superseded system can still have a live worker. Only replace
// that reservation after confirming every dispatched run has safely finished.
func (l *systemLifecycle) retiredDelivery(ctx context.Context, r repository.Repository, p lc.Plan, unit string) bool {
	if p.Loop == nil {
		return false
	}
	states, err := lc.Statuses(ctx, r)
	if err != nil || states[p.Loop.System].Receipt == p.Receipt {
		return false
	}
	for i, s := range p.Stages {
		if s.Unit != unit {
			continue
		}
		id := s.Run
		if s.State == schemelib.StageStateDispatching {
			id, err = l.dispatchedStage(p, i)
			if err != nil || id == 0 {
				return false
			}
		}
		if !s.Claimed() && !s.Uncertain {
			continue
		}
		row, ok := findRunForTrace(l.runs, l.o.runStore, id)
		if !ok || row.Involved != p.Receipt || !(row.Status == workflow.RunConverged && verifiedDeliveryStage(row, p.Receipt, p.Assignment(i)) || row.Status == workflow.RunFailed && workflow.RecoveryReady(row)) {
			return false
		}
	}
	return true
}
