// Workflow metrics use the same run facts as the execution trace. Window filters
// narrow the persistent read before the in-memory ring supplies its newest rows.
package apiserver

import (
	"errors"
	"math"
	"net/http"
	"net/url"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usageplugin"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const metricDate = "2006-01-02"

type workflowMetricQuery struct {
	workflow, scope, status string
	from, to                time.Time
	exclusive               bool
	location                *time.Location
}

func parseWorkflowMetricQuery(q url.Values) (workflowMetricQuery, error) {
	f := workflowMetricQuery{
		workflow: strings.TrimSpace(q.Get("wf")), scope: strings.TrimSpace(q.Get("scope")),
		status: strings.TrimSpace(q.Get("status")), location: time.UTC, exclusive: q.Get("exclusive") == "1",
	}
	if tz := strings.TrimSpace(q.Get("tz")); tz != "" {
		loc, err := time.LoadLocation(tz)
		if err != nil || tz == "Local" {
			return f, errors.New("时区无效")
		}
		f.location = loc
	}
	parse := func(key string) (time.Time, bool, error) {
		raw := strings.TrimSpace(q.Get(key))
		if raw == "" {
			return time.Time{}, false, nil
		}
		if t, err := time.ParseInLocation(metricDate, raw, f.location); err == nil {
			return t.UTC(), true, nil
		}
		t, err := time.Parse(time.RFC3339Nano, raw)
		return t.UTC(), false, err
	}
	from, _, err := parse("from")
	if err != nil {
		return f, errors.New("from 需为有效日期或 RFC3339 时间")
	}
	to, toIsDate, err := parse("to")
	if err != nil {
		return f, errors.New("to 需为有效日期或 RFC3339 时间")
	}
	if toIsDate && !f.exclusive {
		// Keep the inclusive end-of-day convention of the original endpoint.
		to = to.In(f.location).AddDate(0, 0, 1).UTC()
		f.exclusive = true
	}
	f.from, f.to = from, to
	if !to.IsZero() && !from.IsZero() && (to.Before(from) || f.exclusive && to.Equal(from)) {
		return f, errors.New("结束时间须晚于开始时间")
	}
	if f.status != "" && f.status != "completed" && f.status != "active" && f.status != "succeeded" &&
		f.status != "failed" && f.status != "canceled" && f.status != "waiting" {
		return f, errors.New("运行结果筛选无效")
	}
	return f, nil
}

func (f workflowMetricQuery) matches(run workflow.RunRecord) bool {
	started, _ := workflow.EffectiveStartedAt(run)
	if started.IsZero() || !f.from.IsZero() && started.Before(f.from) ||
		!f.to.IsZero() && (started.After(f.to) || f.exclusive && started.Equal(f.to)) {
		return false
	}
	if f.workflow != "" && run.Workflow != f.workflow || f.scope != "" && metricRunScope(run) != f.scope {
		return false
	}
	switch f.status {
	case "completed":
		return workflow.IsTerminalRunStatus(run.Status)
	case "active":
		return !workflow.IsTerminalRunStatus(run.Status)
	case "succeeded":
		return run.Status == workflow.RunConverged || run.Status == schemelib.RunStatusDone || run.Status == schemelib.RunStatusOk || run.Status == schemelib.RunStatusSuccess
	case "failed":
		return run.Status == workflow.RunFailed || run.Status == schemelib.RunStatusError
	case "canceled":
		return run.Status == schemelib.RunStatusCanceled || run.Status == schemelib.RunStatusCancelled
	case "waiting":
		return run.Status == workflow.RunSuspended || run.Status == workflow.RunTriggered
	default:
		return true
	}
}

func metricRunScope(run workflow.RunRecord) string {
	if run.WorkflowScope != "" {
		return run.WorkflowScope
	}
	if p := strings.SplitN(run.Involved, "/", 3); len(p) == 3 && p[0] == schemelib.KindWorkflow && p[2] == run.Workflow {
		return p[1]
	}
	if run.SpecSource == workflow.SpecBuiltin {
		return "builtin"
	}
	return "unknown"
}

// Decode large windows in parallel. History is required for fallback timestamps
// and durations, so the slim list projection would change the metrics. Keep the
// original cursor order and cap auxiliary workers across all requests.
var metricDecodeSlots = make(chan struct{}, 3)

func decodeMetricRows(rows []runtimestore.RunRow) []workflow.RunRecord {
	records := make([]workflow.RunRecord, len(rows))
	workers := min(runtime.GOMAXPROCS(0), 4, max(1, len(rows)/64))
	var wg sync.WaitGroup
	decode := func(from, to int) {
		for i := from; i < to; i++ {
			records[i] = workflow.MetricRunFromRow(rows[i])
		}
	}
	for n := 1; n < workers; n++ {
		start, end := len(rows)*n/workers, len(rows)*(n+1)/workers
		select {
		case metricDecodeSlots <- struct{}{}:
			wg.Go(func() {
				defer func() { <-metricDecodeSlots }()
				decode(start, end)
			})
		default:
			decode(start, end)
		}
	}
	decode(0, len(rows)/workers)
	wg.Wait()
	return records
}

func metricsRunState(d *deps, f workflowMetricQuery, before int64, wanted int) ([]workflow.RunRecord, bool) {
	hot := workflow.RunState{}
	if d.runs != nil {
		hot = d.runs.State()
	}
	out := make([]workflow.RunRecord, 0, len(hot.Runs))
	seen := make(map[int64]bool, len(hot.Runs))
	var lastHot int64
	for _, run := range hot.Runs {
		lastHot = max(lastHot, run.Run)
		seen[run.Run] = true
		if (before == 0 || run.Run < before) && f.matches(run) {
			out = append(out, run)
		}
	}
	hotCount := len(out)
	store := d.o.runStore
	if store == nil {
		return out, false
	}
	// Do not read the latest snapshots twice. The in-memory log may have
	// gaps after a deletion or restart, so stop at the first missing run.
	firstHot := lastHot
	for firstHot > 1 && seen[firstHot-1] {
		firstHot--
	}
	queryStore, queryable := store.(RunQueryStore)
	var since, descendingBefore int64
	pageSize := runStoreMergePage
	if queryable && wanted > 0 {
		descendingBefore = before
		if descendingBefore == 0 {
			descendingBefore = math.MaxInt64
		}
		pageSize = max(64, wanted)
	}
	for {
		var rows []runtimestore.RunRow
		var err error
		if queryable {
			rows, err = queryStore.ListRunsQuery(runtimestore.RunQuery{
				MetricsOnly: true, SkipFrom: firstHot, SkipThrough: lastHot,
				Workflow: f.workflow, StartedFrom: f.from, StartedTo: f.to,
				Since: since, Before: descendingBefore, Limit: pageSize,
			})
		} else {
			rows, err = store.ListRuns(runStoreMergePage, since)
		}
		if err != nil {
			return out[:hotCount], true
		}
		// Keep the original page intact for cursor advancement.
		candidates := make([]runtimestore.RunRow, 0, len(rows))
		pastCursor := false
		for _, row := range rows {
			if before > 0 && row.Run >= before {
				pastCursor = true
				break
			}
			if !seen[row.Run] && (f.workflow == "" || row.Workflow == f.workflow) {
				candidates = append(candidates, row)
			}
		}
		for _, rec := range decodeMetricRows(candidates) {
			if f.matches(rec) {
				out = append(out, rec)
			}
		}
		if pastCursor {
			return out, false
		}
		if len(rows) < pageSize || descendingBefore > 0 && len(out)-hotCount >= wanted {
			break
		}
		next := rows[len(rows)-1].Cursor
		if descendingBefore > 0 {
			if next <= 0 || next >= descendingBefore {
				return out[:hotCount], true
			}
			descendingBefore = next
			continue
		}
		if next <= since {
			return out[:hotCount], true
		}
		since = next
	}
	return out, false
}

func metricTimeWord(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func registerWorkflowMetricsRoute(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/metrics/workflows", func(w http.ResponseWriter, r *http.Request) {
		f, err := parseWorkflowMetricQuery(r.URL.Query())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{schemelib.RunStatusError: err.Error()})
			return
		}
		now := time.Now().UTC()
		runs, degraded := metricsRunState(d, f, 0, 0)
		rows, summary := aggregateWorkflowMetricRows(runs, f.location, now)
		writeJSON(w, http.StatusOK, map[string]any{
			"workflows": rows, "summary": summary, "total": len(rows), "scanned": len(runs),
			"wf": f.workflow, "from": metricTimeWord(f.from), "to": metricTimeWord(f.to),
			"tz": f.location.String(), "degraded": degraded,
			"usageTracking": map[string]any{
				"page": usageplugin.PageID, "enabled": usagePluginOf(d).Enabled(), "toggle": "POST /v1/usage/toggle",
			},
			"generatedAt": now.Format(time.RFC3339Nano),
		})
	})
	mux.HandleFunc("GET /v1/metrics/workflows/runs", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f, err := parseWorkflowMetricQuery(q)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{schemelib.RunStatusError: err.Error()})
			return
		}
		if f.workflow == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{schemelib.RunStatusError: "请选择工作流"})
			return
		}
		if day := q.Get("day"); day != "" {
			start, err := time.ParseInLocation(metricDate, day, f.location)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{schemelib.RunStatusError: "日期无效"})
				return
			}
			end := start.AddDate(0, 0, 1)
			if f.from.IsZero() || start.After(f.from) {
				f.from = start
			}
			if f.to.IsZero() || !end.After(f.to) {
				f.to, f.exclusive = end, true
			}
		}
		before, err := strconv.ParseInt(q.Get("before"), 10, 64)
		if q.Get("before") != "" && (err != nil || before <= 0) {
			writeJSON(w, http.StatusBadRequest, map[string]any{schemelib.RunStatusError: "运行分页游标无效"})
			return
		}
		limit, err := strconv.Atoi(q.Get("limit"))
		if q.Get("limit") != "" && (err != nil || limit < 1 || limit > 100) {
			writeJSON(w, http.StatusBadRequest, map[string]any{schemelib.RunStatusError: "每页运行条数须为 1 至 100"})
			return
		}
		if limit == 0 {
			limit = 25
		}
		runs, degraded := metricsRunState(d, f, before, limit+1)
		sort.Slice(runs, func(i, j int) bool { return runs[i].Run > runs[j].Run })
		now := time.Now().UTC()
		ready := make([]workflowMetricRun, 0, min(limit, len(runs)))
		for _, run := range runs[:min(limit, len(runs))] {
			ready = append(ready, buildWorkflowMetricRun(run, workflow.BuildRunMetrics(run, now)))
		}
		next := int64(0)
		if len(runs) > limit {
			next = runs[limit-1].Run
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"items": ready, "hasMore": next > 0, "nextCursor": next, "degraded": degraded,
		})
	})
	mux.HandleFunc("GET /v1/metrics/workflows/runs/{run}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("run"), 10, 64)
		if err != nil || id <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{schemelib.RunStatusError: "运行编号无效"})
			return
		}
		run, ok := findRunForTrace(d.runs, d.o.runStore, id)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{schemelib.RunStatusError: "运行记录不存在"})
			return
		}
		now := time.Now().UTC()
		metric := workflow.BuildRunMetrics(run, now)
		type transition struct {
			From string `json:"from"`
			To   string `json:"to"`
			On   string `json:"on"`
			At   string `json:"at"`
		}
		history := make([]transition, 0, len(run.History))
		for _, h := range run.History {
			history = append(history, transition{h.From, h.To, h.On, h.At})
		}
		// Only send timing and numeric receipt data, even when the trace has full prompts.
		children := make([]workflowMetricRun, 0, len(run.SubRuns))
		hot := map[int64]workflow.RunRecord{}
		if d.runs != nil {
			for _, record := range d.runs.State().Runs {
				hot[record.Run] = record
			}
		}
		qstore, queryable := d.o.runStore.(RunQueryStore)
		for _, child := range run.SubRuns[:min(24, len(run.SubRuns))] {
			record, found := hot[child.Run]
			if !found && queryable {
				if rows, err := qstore.ListRunsQuery(runtimestore.RunQuery{Run: child.Run, Limit: 1}); err == nil && len(rows) == 1 {
					record, found = workflow.RunRecordFromRow(rows[0]), true
				}
			}
			if found {
				children = append(children, buildWorkflowMetricRun(record, workflow.BuildRunMetrics(record, now)))
			} else {
				children = append(children, workflowMetricRun{Run: child.Run, Title: child.ItemKey, Status: child.Status})
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"run": buildWorkflowMetricRun(run, metric), "metrics": metric, "history": history,
			"calls": workflow.MetricCallRows(run), "children": children, "childCount": len(run.SubRuns),
			"historyLimited": len(run.History) >= 64,
		})
	})
}
