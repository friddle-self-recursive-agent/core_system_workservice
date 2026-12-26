package apiserver

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/report"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

// enqueueWaiting creates a coalesced waiting plan for a system (no stages, no
// dispatch). The deterministic scheduler promotes it when admission allows.
func (l *systemLifecycle) enqueueWaiting(ctx context.Context, repo repository.Repository, g *lc.Graph, sys lc.System, target, action, revision, operation, scheme string, pending map[string]string, changes, reports []string) (string, error) {
	policy := g.SyncFlowPolicy(sys.Name)
	waveID := "direct"
	if policy != nil {
		idx, _ := policy.WaveOf(g, sys.Name)
		waveID = policy.WaveID(idx)
	}
	queuedAt := time.Now().UTC().Format(time.RFC3339Nano)
	p := g.WaitingPlan(sys, target, changes, pending, reports, waveID, queuedAt, operation, scheme)
	stateRef := l.stateReport(ctx, sys.Name, target, action, revision, "waiting", "queued",
		fmt.Sprintf("进入等待队列：%s @ %s（%s）", target, revision, action), reports...)
	p.Reports = appendUniqueRef(p.Reports, stateRef)
	p.Digest = lc.Hash(p)
	rec := p.Record(sys.Scope, 0)
	if _, _, err := repo.Write(ctx, rec, "system-channel", reportsFirst(reports)); err != nil {
		return "", err
	}
	return lc.ID(rec), nil
}

func reportsFirst(reports []string) string {
	if len(reports) > 0 {
		return reports[0]
	}
	return ""
}

// admittedOutcome reports whether a runtime report verdict/outcome passed.
func admittedOutcome(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "passed", "pass", "ok", "success", "accepted", "converged", "integration-passed", "integration_passed", "integration_acceptance", "integration-acceptance":
		return true
	}
	return false
}

// integrationAccepted checks for a passed AcceptanceReport covering a wave's
// systems or group. Deterministic pure read of committed reports.
func (l *systemLifecycle) integrationAccepted(g *lc.Graph, policy *lc.SyncFlowPolicy, waveIdx int) bool {
	names := map[string]bool{}
	for _, n := range g.WaveSystems(policy, waveIdx) {
		names[n] = true
	}
	scope := ""
	if policy != nil && waveIdx >= 0 && waveIdx < len(policy.Waves) {
		scope = policy.Waves[waveIdx].System
	}
	for _, node := range g.Nodes {
		if node.Kind != report.Kind {
			continue
		}
		spec, ok := report.Object(g.Object(node.ID))
		if !ok || spec.Type != report.TypeAcceptance {
			continue
		}
		if !admittedOutcome(spec.Outcome) && !admittedOutcome(spec.Verdict) {
			continue
		}
		if spec.System == "" || names[spec.System] {
			return true
		}
		if scope != "" && (spec.System == scope || g.SystemTree.Contains(scope, spec.System)) {
			return true
		}
	}
	return false
}

// scheduleWaitingLocked promotes waiting systems under the deterministic
// sync_flow_policy (maxSyncing, queue order, waves and gates). Returns
// promoted ChangePlan receipts. Caller holds l.mu.
func (l *systemLifecycle) scheduleWaitingLocked(ctx context.Context, repo repository.Repository, g *lc.Graph) ([]string, error) {
	entries := g.WaitingEntries()
	if len(entries) == 0 {
		return nil, nil
	}
	states := map[string]string{}
	for _, sys := range g.Systems {
		states[sys.Name] = sys.State
	}
	// Refresh waiting plan wave/queue metadata for display. Only write on change.
	for i := range entries {
		e := &entries[i]
		if e.Entry.Loop == nil {
			continue
		}
		changed := false
		if e.Entry.Plan.Wave != e.WaveID {
			e.Entry.Plan.Wave = e.WaveID
			changed = true
		}
		if e.Entry.Loop.Wave != e.WaveID {
			e.Entry.Loop.Wave = e.WaveID
			changed = true
		}
		if e.Entry.Loop.QueuePosition != e.Position {
			e.Entry.Loop.QueuePosition = e.Position
			changed = true
		}
		if changed {
			if _, _, err := repo.Write(ctx, e.Entry.Plan.Record(e.System.Scope, e.Entry.Revision), "scheduler:queue", ""); err == nil {
				e.Entry.Revision++
			} else {
				return nil, err
			}
		}
	}
	var promoted []string
	for i := range entries {
		e := &entries[i]
		policy := e.Policy
		limit := 1
		waveLimit := 1
		waveID := e.WaveID
		if policy != nil {
			limit = policy.GlobalLimit()
			waveLimit = policy.WaveLimit(e.WaveIndex)
			waveID = policy.WaveID(e.WaveIndex)
			// Gates: earlier waves must be all insync; integration acceptance
			// gate on the previous wave (or first wave) blocks admission.
			gateOK := true
			for j := 0; j < e.WaveIndex; j++ {
				for _, name := range g.WaveSystems(policy, j) {
					if states[name] != "insync" {
						gateOK = false
						break
					}
				}
				if gateOK && policy.WaveGate(j) == "integration_acceptance" && !l.integrationAccepted(g, policy, j) {
					gateOK = false
				}
				if !gateOK {
					break
				}
			}
			if gateOK && e.WaveIndex == 0 && policy.WaveGate(0) == "integration_acceptance" {
				gateOK = l.integrationAccepted(g, policy, 0)
			}
			if !gateOK {
				continue
			}
		}
		// Count currently syncing systems; local states updated after each promotion
		// so multiple promotions in one tick respect limits.
		totalSyncing := 0
		waveSyncing := 0
		for name, state := range states {
			if state != "syncing" {
				continue
			}
			totalSyncing++
			if policy != nil {
				if idx, _ := policy.WaveOf(g, name); idx == e.WaveIndex {
					waveSyncing++
				}
			} else {
				waveSyncing++
			}
		}
		if totalSyncing >= limit || waveSyncing >= waveLimit {
			continue
		}
		// Promote: supersede waiting plan, then write the syncing plan with all
		// coalesced changes/reports and admission evidence.
		old := e.Entry.Plan
		old.Phase = "Superseded"
		if _, _, err := repo.Write(ctx, old.Record(e.System.Scope, e.Entry.Revision), "scheduler:admit", ""); err != nil {
			return promoted, err
		}
		next := g.PromotePlan(e.Entry, e.System, waveID, e.Position)
		stateRef := l.stateReport(ctx, e.System.Name, next.Target, "admitted", waveID, "syncing", "admitted",
			fmt.Sprintf("队列准入：%s（%s，位置 %d）", e.System.Name, waveID, e.Position), next.Reports...)
		next.Reports = appendUniqueRef(next.Reports, stateRef)
		next.Digest = lc.Hash(next)
		rec := next.Record(e.System.Scope, 0)
		if _, _, err := repo.Write(ctx, rec, "scheduler:admit", next.Ref); err != nil {
			return promoted, err
		}
		promoted = append(promoted, lc.ID(rec))
		states[e.System.Name] = "syncing"
	}
	return promoted, nil
}

// scheduleWaiting runs the deterministic scheduler under l.mu.
func (l *systemLifecycle) scheduleWaiting(ctx context.Context) ([]string, error) {
	repo, ok := l.objects.(repository.Repository)
	if !ok {
		return nil, nil
	}
	ctx = repository.WithDocumentAccess(ctx, "scheduler", func(_, a string) bool { return a == "read" || a == "write" })
	l.mu.Lock()
	defer l.mu.Unlock()
	g, err := l.graph(ctx)
	if err != nil {
		return nil, err
	}
	return l.scheduleWaitingLocked(ctx, repo, g)
}

// pendingChangesFromWaiting returns sorted display changes for coalesced pending inputs.
func pendingChangesFromWaiting(p lc.Plan) []string {
	out := append([]string(nil), p.Changes...)
	seen := map[string]bool{}
	for _, c := range out {
		seen[c] = true
	}
	if p.Loop != nil {
		keys := make([]string, 0, len(p.Loop.Pending))
		for k := range p.Loop.Pending {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			entry := k + " @ " + p.Loop.Pending[k]
			if !seen[entry] {
				out = append(out, entry)
				seen[entry] = true
			}
		}
	}
	return out
}

// Schedule runs one deterministic admission tick (test/API helper).
func (l *systemLifecycle) Schedule() ([]string, error) {
	return l.scheduleWaiting(context.Background())
}
