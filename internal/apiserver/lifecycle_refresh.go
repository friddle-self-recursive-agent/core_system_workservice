package apiserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	aq "github.com/friddle-self-recursive-agent/core_system_workservice/internal/agentquestions"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type runTerminator interface {
	TerminateRuns(time.Time, []int64, string) workflow.TerminateReport
}

// refresh records a replacement plan for every target system. Each keeps its
// own receipt and loop, so the reconciler advances them under the same
// concurrency, approval and evidence rules as any other round.
func (l *systemLifecycle) refresh(ctx context.Context, repo repository.Repository, g *lc.Graph, p *lc.Plan, actor string, force bool) error {
	now := time.Now()
	for _, name := range p.Systems {
		sys, ok := g.System(name)
		if !ok {
			continue
		}
		prior, runs, err := l.supersede(ctx, repo, g, sys, p.Receipt, actor, force)
		if err != nil {
			return err
		}
		if len(runs) > 0 {
			if t, ok := l.runs.(runTerminator); ok {
				report := t.TerminateRuns(now, runs, "管理员重新规划，放弃本次执行 · "+actor)
				p.Changes = append(p.Changes, fmt.Sprintf("%s · 放弃运行 %s · 终态化 %d/%d", name, joinRuns(runs), report.Terminated, len(runs)))
			}
		}
		// The plan that asked no longer accepts a decision.
		l.withdrawRecoveries(sys.Receipt, "计划已被重新规划取代，无需恢复", actor)
		if policy := g.SyncFlowPolicy(sys.Name); policy != nil && policy.EnabledPolicy() {
			receipt, err := l.enqueueWaiting(ctx, repo, g, sys, sys.Root, "refresh", p.Receipt, "refresh", p.Scheme,
				map[string]string{sys.Root: p.Receipt}, []string{"refresh " + p.Receipt}, nil)
			if err != nil {
				return err
			}
			p.Changes = append(p.Changes, name+" · 新等待计划 "+receipt)
			continue
		}
		next := g.RevisionPlan(sys, sys.Root, "refresh "+p.Receipt, p.Scheme)
		if prior != nil {
			carryCycle(prior.Plan, &next, false)
		}
		next.Ref, next.Loop.Actor = p.Receipt, actor
		if len(next.Blockers) > 0 {
			next.MarkFailed(strings.Join(next.Blockers, "；"))
		}
		next.Digest = lc.Hash(next)
		rec := next.Record(sys.Scope, 0)
		if _, err := repo.Get(ctx, rec.Kind, rec.Scope, rec.Name); err == nil {
			continue
		} else if !errors.Is(err, repository.ErrNotFound) {
			return err
		}
		if _, _, err := repo.Write(ctx, rec, "lifecycle:"+actor, p.Receipt); err != nil {
			return err
		}
		p.Changes = append(p.Changes, name+" · 新计划 "+lc.ID(rec))
	}
	return nil
}

// supersede retires the system's current plan. Finished and failed rounds
// stay as recorded. A stage that still waits for a worker needs force: the
// administrator then owns the decision to stop waiting.
func (l *systemLifecycle) supersede(ctx context.Context, repo repository.Repository, g *lc.Graph, sys lc.System, receipt, actor string, force bool) (*lc.PlanEntry, []int64, error) {
	i := slices.IndexFunc(g.Plans, func(e lc.PlanEntry) bool { return e.Receipt == sys.Receipt })
	if i < 0 {
		return nil, nil, nil
	}
	entry := g.Plans[i]
	parts := strings.Split(entry.Receipt, "/")
	if len(parts) != 3 {
		return &entry, nil, nil
	}
	obj, err := repo.Get(ctx, parts[0], parts[1], parts[2])
	if errors.Is(err, repository.ErrNotFound) {
		return &entry, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	old, err := lc.ReadPlan(obj)
	if err != nil {
		return nil, nil, err
	}
	live := old.Loop != nil && (old.Loop.State == "syncing" || old.Loop.State == "waiting")
	var runs []int64
	for j := range old.Stages {
		s := &old.Stages[j]
		if !s.Claimed() && !s.Uncertain {
			continue
		}
		if !force {
			return nil, nil, fmt.Errorf("%s 仍在等待运行回执，未重新规划", sys.Name)
		}
		runs = append(runs, s.Run)
		s.State, s.Uncertain, s.WaitingFor = schemelib.StageStateFailed, false, ""
		old.Warnings = append(old.Warnings, fmt.Sprintf("管理员重新规划，放弃运行 #%d；其后续回执不再采纳", s.Run))
	}
	if !live && len(runs) == 0 {
		return &entry, nil, nil
	}
	old.Phase = schemelib.ChangePhaseSuperseded
	for k := range old.Stages {
		old.Stages[k].PreapprovedBy = ""
	}
	if _, _, err := repo.Write(ctx, old.Record(obj.Scope, obj.ResourceVersion), "lifecycle:"+actor, receipt); err != nil {
		return nil, nil, err
	}
	return &entry, runs, nil
}

func (l *systemLifecycle) withdrawRecoveries(plan, note, actor string) {
	store := l.o.agentQuestions
	if store == nil {
		return
	}
	for _, q := range store.Pending(0) {
		if q.Source == aq.SourceLifecycle && q.Plan == plan {
			_ = store.Withdraw(q.CallID, note, actor)
		}
	}
}

func joinRuns(runs []int64) string {
	parts := make([]string, len(runs))
	for i, run := range runs {
		parts[i] = fmt.Sprintf("#%d", run)
	}
	return strings.Join(parts, "、")
}
