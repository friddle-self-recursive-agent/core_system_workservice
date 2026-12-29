package apiserver

import (
	"context"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/pagination"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// Visit persisted runs in bounded batches. The hot log wins on overlap.
// Neither view needs to retain full historical records or model snapshots.
func (d *deps) visitWorkRuns(ctx context.Context, history bool, visit func(workflow.RunRecord)) error {
	return d.visitWorkRunRange(ctx, history, 0, 0, visit)
}

// first and last are inclusive. Zero leaves that side unbounded.
func (d *deps) visitWorkRunRange(ctx context.Context, history bool, first, last int64, visit func(workflow.RunRecord)) error {
	hot := map[int64]bool{}
	var lastHot int64
	if d.runs != nil {
		for _, run := range d.runs.State().Runs {
			if err := ctx.Err(); err != nil {
				return err
			}
			if run.Run >= first && (last == 0 || run.Run <= last) && !hot[run.Run] {
				visit(run)
				hot[run.Run] = true
				lastHot = max(lastHot, run.Run)
			}
		}
	}
	store := d.o.runStore
	if store == nil {
		return nil
	}
	// Only skip the contiguous tail. Holes can still contain persisted rows.
	firstHot := lastHot
	for firstHot > 1 && hot[firstHot-1] {
		firstHot--
	}
	query, ok := store.(RunQueryStore)
	since := max(0, first-1)
	for {
		limit := 500
		if last > 0 {
			if since >= last {
				return nil
			}
			limit = int(min(500, last-since))
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		var rows []runtimestore.RunRow
		var err error
		if ok {
			rows, err = query.ListRunsQuery(runtimestore.RunQuery{Since: since, Limit: limit, WorkIndex: true, Slim: !history, SkipFrom: firstHot, SkipThrough: lastHot})
		} else {
			rows, err = store.ListRuns(limit, since)
		}
		if err != nil {
			return err
		}
		before := since
		for _, row := range rows {
			since = max(since, row.Run)
			if !hot[row.Run] && row.Run > before && (last == 0 || row.Run <= last) {
				visit(workflow.RunRecordFromRow(row))
			}
		}
		if since == before {
			return nil
		}
	}
}

func runScopeSystem(run workflow.RunRecord) (string, string) {
	scope := workValue(run.WorkflowScope, "global")
	involved, _, _ := strings.Cut(run.Involved, ",")
	system := workSystem(scope, involved)
	if run.RunRequest != nil {
		return scope, run.RunRequest.System
	}
	if system == "" {
		for _, a := range run.NodeArtifacts {
			if system = workSystem(a.Scope, ""); system != "" {
				break
			}
		}
	}
	return scope, system
}

// Canonicalize the system filter only. Preserve the persisted scope for
// trace links, authorization and replay.
func (d *deps) workOwner(ctx context.Context) func(string) string {
	var systems lifecycle.WorkflowSystems
	if d.objects != nil {
		systems, _ = lifecycle.LoadWorkflowSystems(ctx, d.objects)
	}
	v := visibility(ctx)
	return func(name string) string {
		if owner := systems.Owners[name]; owner != "" && v.system(owner) {
			return owner
		}
		return name
	}
}

type workspaceRun struct {
	number, seq int64
	event       string
	started     time.Time
	row         map[string]any
}

func (d *deps) serveWorkspaceRuns(w http.ResponseWriter, r *http.Request, collapse bool, mode string, triggerAt func(int64) (time.Time, bool)) {
	q := r.URL.Query()
	facets := workFacets{}
	counts, running := map[string]int{}, map[string]int{}
	rows := []workspaceRun{}
	owner := d.workOwner(r.Context())
	catalog := sessionpolicy.ReadWorkflowCatalog(r.Context(), d.objects)
	hidden := 0
	now := time.Now().UTC()
	err := d.visitWorkRuns(r.Context(), true, func(run workflow.RunRecord) {
		scope, system := runScopeSystem(run)
		system = owner(system)
		facets.count("scope", scope)
		facets.count("system", system)
		facets.count("status", run.Status)
		if status := q.Get("status"); status != "" && run.Status != status {
			return
		}
		if q.Get("scope") != "" && q.Get("scope") != scope || q.Get("system") != "" && q.Get("system") != system {
			return
		}
		if id := q.Get("run"); id != "" && id != strconv.FormatInt(run.Run, 10) {
			return
		}
		if !slices.Contains(q["matchWorkflow"], run.Workflow) && !slices.Contains(q["matchStatus"], run.Status) && !pagination.Matches(q.Get("q"), strconv.FormatInt(run.Run, 10), run.Workflow, run.Title, run.Description, run.Type, run.Status, run.Phase, run.EventID, run.DedupKey, run.Involved, run.Owner, run.Target, system, scope) {
			return
		}
		key := run.Workflow
		entry, bound := catalog["Workflow/"+scope+"/"+run.Workflow]
		if bound {
			key = entry.Key()
		}
		counts[key]++
		active := run.ActiveExecution()
		if active {
			running[key]++
		}
		if wf := q.Get("workflow"); wf != "" && wf != run.Workflow && wf != key {
			return
		}
		judge := collapse && workflow.IsJudgeOnlyRun(run)
		if judge {
			hidden++
			if q.Get("showJudge") != "1" {
				return
			}
		}
		started, _ := resolveRunStartedAt(run, triggerAt)
		run.StartedAt = started
		timing, reasons := runTimeMetrics(run, now)
		item := map[string]any{"run": run.Run, "workflow": run.Workflow, "scope": scope, "system": system, "status": run.Status, "replayOf": run.ReplayOf, "controls": d.runControls(run),
			"phase": run.Phase, "title": run.Title, "description": run.Description, "titleSource": run.TitleSource, "involved": run.Involved, "startedAt": formatRunStartedAt(started), "triggerSeq": run.TriggerSeq, "eventId": run.EventID,
			"type": run.Type, "target": run.Target, "owner": run.Owner, "judgeOnly": judge, "totalElapsed": timing["totalElapsed"], "suspendWhy": run.SuspendWhy, "activeExecution": active}
		if !terminalRunStatus(run.Status) && len(reasons) > 0 {
			item["attentionReasons"] = reasons
			item["attention"] = true
		}
		if bound {
			item["catalog"] = entry
		}
		projectFailure(item, run)
		rows = append(rows, workspaceRun{run.Run, run.TriggerSeq, run.Type, started, item})
	})
	if err != nil {
		writeObjErr(w, err)
		return
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if q.Get("sort") == "event" {
			if a.event != b.event {
				return a.event < b.event
			}
			if a.seq != b.seq {
				return a.seq > b.seq
			}
		}
		if !a.started.Equal(b.started) {
			return a.started.After(b.started)
		}
		return a.number > b.number
	})
	size, _ := strconv.Atoi(q.Get("limit"))
	if size < 1 || size > 100 {
		size = 25
	}
	page, _ := strconv.Atoi(q.Get("page"))
	pages := max(1, (len(rows)+size-1)/size)
	page = min(pages, max(page, 1))
	items := make([]map[string]any, 0, size)
	for _, row := range rows[(page-1)*size : min(page*size, len(rows))] {
		items = append(items, row.row)
	}
	writeJSON(w, 200, map[string]any{"runs": items, "count": len(items), "total": len(rows), "facets": facets, "pages": pages, "page": page,
		"workflowCounts": counts, "runningCounts": running, "judgeOnly": map[string]any{"mode": mode, "collapse": collapse, "hidden": hidden}})
}

func reportTags(tags []string, more ...string) []string {
	for _, tag := range more {
		if tag != "" && !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}
	return tags
}
