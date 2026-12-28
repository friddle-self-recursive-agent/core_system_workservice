package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/report"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// Reports and plan receipts are the durable queue and acknowledgement.
// This snapshot is for visibility only. Restarting never resets ownership.
type collectorQueue struct {
	sync.Mutex
	checked time.Time
	items   []collectorHold
}
type collectorHold struct {
	Run    int64  `json:"run"`
	System string `json:"system"`
	Ticket string `json:"ticket"`
	Report string `json:"report"`
	State  string `json:"state"`
	Plan   string `json:"plan,omitempty"`
	Reason string `json:"reason,omitempty"`
}

func (l *systemLifecycle) collectorQueueView(w http.ResponseWriter, r *http.Request) {
	if !l.admin(r) {
		http.Error(w, "forbidden", 403)
		return
	}
	q := &l.backlog
	q.Lock()
	stamp, items := q.checked, q.items
	q.Unlock()
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, 200, lc.Map{"checked": stamp, "items": items, "count": len(items)})
}

func wasHeld(row workflow.RunRecord, s report.Spec, ref string) bool {
	if row.Status != workflow.RunConverged || row.ParentRun != 0 || row.ReplayOf != 0 || row.Run != s.Run || row.EventID == "" || row.DedupKey == "" || !slices.Contains(s.Evidence, "event/"+row.EventID) {
		return false
	}
	for _, a := range row.NodeArtifacts {
		if a.Kind != "NodeResult" || a.Phase == "" || a.Node == "" {
			continue
		}
		var d struct{ Kind, Report, System, Ticket, SourceRef, Instance, Route, Plan string }
		if json.Unmarshal([]byte(a.Summary), &d) != nil || d.Kind != "Collector" || d.Plan != "" || d.Report != ref || d.System != s.System || d.Ticket != s.Revision || d.SourceRef != row.DedupKey || d.Instance != s.Source || d.Route != s.Verdict {
			continue
		}
		for _, h := range row.History {
			if h.From == a.Phase && h.To != h.From && h.On == "held" {
				return true
			}
		}
	}
	return false
}

// An already linked observation covers earlier observations for the same
// ticket. A later occurrence is distinct evidence, never silently discarded.
func outstandingReports(g *lc.Graph) []report.Spec {
	linked := map[string]bool{}
	for _, p := range g.Plans {
		for _, ref := range p.Reports {
			linked[ref] = true
		}
	}
	high := map[string]int64{}
	var candidates []report.Spec
	for _, n := range g.Nodes {
		if n.Kind != report.Kind || n.Scope != "global" {
			continue
		}
		s, ok := report.Object(g.Object(n.ID))
		if !ok || s.Run <= 0 || s.Revision == "" || !strings.HasPrefix(s.Source, "ServiceInstance/"+s.System+"/") || n.Name != report.NameOf(s) {
			continue
		}
		if !(s.Type == report.TypeBug && s.Target == "WorkloadBug/"+s.System+"/"+s.Revision && s.Verdict == "code" || s.Type == "IncidentReport" && s.Target == "IncidentReport/"+s.System+"/"+s.Revision && s.Verdict == "ops") {
			continue
		}
		if linked[n.ID] {
			high[s.Target] = max(high[s.Target], s.Run)
			continue
		}
		candidates = append(candidates, s)
	}
	candidates = slices.DeleteFunc(candidates, func(s report.Spec) bool { return high[s.Target] >= s.Run })
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Run < candidates[j].Run })
	return candidates
}

// Called only by the lifecycle ticker, outside the plan mutex. Admission
// checks the current graph again while holding that mutex.
func (l *systemLifecycle) recoverCollectors(ctx context.Context, g *lc.Graph) {
	if g == nil || l.o.eventLog == nil || l.sch == nil {
		return
	}
	q := &l.backlog
	q.Lock()
	recent := time.Since(q.checked) < time.Minute
	q.Unlock()
	if recent {
		return
	}
	policy, err := l.sch.CollectorPolicy()
	if err != nil || !policy.Enabled || !policy.SystemRouting {
		return
	}
	var order []string
	selected := map[string]report.Spec{}
	records := map[string]workflow.RunRecord{}
	for _, s := range outstandingReports(g) {
		if ctx.Err() != nil {
			return
		}
		row, ok := findRunForTrace(l.runs, l.o.runStore, s.Run)
		ref := "Report/global/" + report.NameOf(s)
		if !ok || !wasHeld(row, s, ref) {
			continue
		}
		if _, seen := selected[s.Target]; !seen {
			order = append(order, s.Target)
		}
		selected[s.Target], records[s.Target] = s, row
	}
	busy := map[string]bool{}
	items := make([]collectorHold, 0, len(order))
	for _, key := range order {
		s, row := selected[key], records[key]
		sys, ok := g.System(s.System)
		rule, valid := scheme.SystemRule(sys.State)
		item := collectorHold{Run: s.Run, System: s.System, Ticket: s.Revision, Report: "Report/global/" + report.NameOf(s), State: "held", Reason: sys.State, Plan: sys.Receipt}
		if ok && valid && (rule.OnChange == "plan" || rule.OnChange == "retry") && !busy[s.System] {
			events, e := l.o.eventLog.QueryEvents(opslog.EventQuery{EventID: row.EventID, Limit: 2, ShowInfra: true})
			item.State, item.Reason = "blocked", "缺少唯一原始事件"
			if e == nil && len(events) == 1 {
				raw, e := l.admitObservation(ctx, row, events[0], &s)
				var result struct {
					Decision string
					Result   struct{ Plan, Reason string }
				}
				if e != nil {
					item.Reason = e.Error()
				} else if json.Unmarshal(raw, &result) == nil {
					item.State, item.Reason, item.Plan = result.Decision, result.Result.Reason, result.Result.Plan
					if result.Decision == "advance" && result.Result.Plan != "" {
						busy[s.System] = true
						item.State = "admitted"
					}
				}
			}
		} else if busy[s.System] {
			item.Reason = "已有本轮入队计划"
			item.Plan = ""
		}
		items = append(items, item)
	}
	q.Lock()
	q.items, q.checked = items, time.Now().UTC()
	q.Unlock()
}
