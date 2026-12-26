package apiserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docstatus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// batchPlan coalesces a batch of design document events into ONE plan input per
// affected system. Events still reached index/audit subscribers; only lifecycle
// planning was deferred. Revisions for the same document collapse to the latest.
func (l *systemLifecycle) batchPlan(ctx context.Context, events []eventbus.Event) []string {
	repo, ok := l.objects.(repository.Repository)
	if !ok || len(events) == 0 {
		return nil
	}
	ctx = repository.WithDocumentAccess(ctx, "cored-change", func(_, a string) bool { return a == "read" || a == "write" })
	l.mu.Lock()
	defer l.mu.Unlock()
	g, err := l.graph(ctx)
	if err != nil {
		return nil
	}
	type pendingEvent struct {
		involved string
		ref      string
		action   string
		revision string
		report   string
	}
	bySystem := map[string][]pendingEvent{}
	var order []string
	seen := map[string]bool{}
	for _, e := range events {
		kind, _, _ := strings.Cut(e.Involved, "/")
		if kind != "DesignDoc" && kind != schemelib.KindDoc {
			continue
		}
		status := e.DocStatus
		if status == "" && scheme.IsReferenceDoc(e.DocType) {
			status = docstatus.Reference
		}
		if status == docstatus.Reference || status == docstatus.Disabled || e.DocScope == "devops" {
			continue
		}
		key := g.ResolveSystem(lc.SystemOf(e.Involved), l.sch)
		names := g.SystemsFor(g.Impact(e.Involved))
		if key != "" && key != "global" && key != "builtin" {
			names = append([]string{key}, names...)
		}
		ref := e.Ref
		if ref == "" {
			ref = e.DedupKey
		}
		pe := pendingEvent{involved: e.Involved, ref: ref, action: e.Action, revision: e.Revision, report: reportEventRef(e)}
		added := map[string]bool{}
		for _, name := range names {
			name = g.ResolveSystem(name, l.sch)
			if name == "" || added[name] {
				continue
			}
			added[name] = true
			if _, exists := g.System(name); !exists {
				continue
			}
			if !seen[name] {
				seen[name] = true
				order = append(order, name)
			}
			// Coalesce repeated revisions of the same document to the latest one.
			list := bySystem[name]
			replaced := false
			for i := range list {
				if list[i].involved == pe.involved {
					list[i] = pe
					replaced = true
					break
				}
			}
			if !replaced {
				list = append(list, pe)
			}
			bySystem[name] = list
		}
	}
	var results []string
	for _, name := range order {
		sys, ok := g.System(name)
		if !ok || sys.Source != schemelib.KindServiceDesc {
			continue
		}
		list := bySystem[name]
		if len(list) == 0 {
			continue
		}
		pending := map[string]string{}
		var changes, reports []string
		lastRef := ""
		for _, pe := range list {
			pending[pe.involved] = pe.ref
			changes = append(changes, pe.action+" "+pe.involved+" @ "+pe.revision)
			if pe.report != "" {
				reports = appendUniqueRef(reports, pe.report)
			}
			if pe.ref != "" {
				lastRef = pe.ref
			}
		}
		rule, _ := scheme.SystemRule(sys.State)
		switch rule.OnChange {
		case "plan", "retry":
			policy := g.SyncFlowPolicy(name)
			if policy != nil && policy.EnabledPolicy() {
				receipt, err := l.enqueueWaiting(ctx, repo, g, sys, sys.Root, "batch", fmt.Sprintf("%d 项", len(list)), "update", "",
					pending, changes, reports)
				if err != nil {
					return results
				}
				results = appendUniqueRef(results, receipt)
				continue
			}
			target := list[0].involved
			for _, pe := range list[1:] {
				if strings.SplitN(pe.involved, "/", 2)[0] != strings.SplitN(target, "/", 2)[0] {
					target = sys.Root
					break
				}
			}
			plan := g.RevisionPlan(sys, target, strings.Join(changes, "；"), "")
			plan.Ref = lastRef
			plan.Loop.Actor = "system-channel"
			plan.Changes = changes
			plan.Reports = appendUniqueRef(plan.Reports, reports...)
			stateRef := l.stateReport(ctx, name, target, "batch", fmt.Sprintf("%d 项", len(list)), "syncing", "planned",
				fmt.Sprintf("批量输入合并：%d 项", len(list)), reports...)
			plan.Reports = appendUniqueRef(plan.Reports, stateRef)
			if len(plan.Blockers) > 0 {
				if sys.Legacy && !g.HasPolicy(sys) {
					plan.Phase = schemelib.ChangePhaseBlocked
					plan.Loop = nil
				} else {
					plan.MarkFailed(strings.Join(plan.Blockers, "；"))
				}
			}
			plan.Digest = lc.Hash(plan)
			rec := plan.Record(sys.Scope, 0)
			if _, _, err := repo.Write(ctx, rec, "system-channel", lastRef); err != nil {
				return results
			}
			results = appendUniqueRef(results, lc.ID(rec))
		case "queue":
			for i := range g.Plans {
				entry := g.Plans[i]
				if entry.Receipt != sys.Receipt {
					continue
				}
				a := entry.Loop
				if a == nil {
					continue
				}
				if a.Pending == nil {
					a.Pending = map[string]string{}
				}
				for _, pe := range list {
					a.Pending[pe.involved] = pe.ref
					if a.State == "waiting" {
						entry.Plan.Changes = appendUniqueString(entry.Plan.Changes, pe.action+" "+pe.involved+" @ "+pe.revision)
					}
				}
				a.PendingDiff = g.DeliveryChanges(entry.Plan, sys)
				a.QueuedRevisions = len(a.Pending)
				a.LatestRevision = list[len(list)-1].revision
				stateRef := l.stateReport(ctx, name, sys.Root, "batch", fmt.Sprintf("%d 项", len(list)), a.State, "queued",
					fmt.Sprintf("批量修订排队：%d 项", len(list)), reports...)
				entry.Plan.Reports = appendUniqueRef(entry.Plan.Reports, append(reports, stateRef)...)
				if _, _, err := repo.Write(ctx, entry.Record(sys.Scope, entry.Revision), "system-channel", lastRef); err != nil {
					return results
				}
				results = appendUniqueRef(results, sys.Receipt)
				break
			}
		}
	}
	return results
}
