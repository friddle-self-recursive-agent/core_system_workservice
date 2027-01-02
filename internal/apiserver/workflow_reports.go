package apiserver

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/pagination"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/report"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// StandaloneRunReporter records only the workflow outcome. An AcceptanceReport
// requires its own independent evidence and remains owned by lifecycle.
func StandaloneRunReporter(repo report.Writer) func(workflow.RunRecord) {
	return func(run workflow.RunRecord) {
		if run.Run < 1 || run.Workflow == "" || !workflow.IsTerminalRunStatus(run.Status) || run.HasReviewedInputs() || strings.HasPrefix(run.Involved, "ChangePlan/") || (run.RunRequest != nil && run.RunRequest.Stage != "") {
			return
		}
		scope, system := runScopeSystem(run)
		label := "执行失败"
		switch run.Status {
		case workflow.RunConverged, "done", "ok", "success":
			label = "已完成"
		case "canceled", "cancelled":
			label = "已取消"
		}
		// No prompts, session contents, artifact names or user-supplied notes
		// belong in the globally indexed summary.
		spec := report.Spec{Type: report.TypeStage, System: system, Target: "Workflow/" + scope + "/" + run.Workflow, Run: run.Run, Stage: "workflow", Action: "run:terminal", Outcome: run.Status,
			Summary: fmt.Sprintf("工作流 #%d %s，记录了 %d 份节点产物。", run.Run, label, len(run.NodeArtifacts))}
		if _, err := report.Record(report.WithWriteAccess(context.Background()), repo, spec); err != nil {
			log.Printf("workflow #%d stage report: %v", run.Run, err)
		}
	}
}

// Read only published reports. A completed run, a log line and a report
// are different things. In particular, a BugReport need not have a ticket.
type workflowReport struct {
	Title     string `json:"title,omitempty"`
	Stage     string `json:"stage,omitempty"`
	Outcome   string `json:"outcome,omitempty"`
	Scope     string `json:"scope"`
	Name      string `json:"name"`
	Run       int64  `json:"run"`
	Workflow  string `json:"workflow"`
	System    string `json:"system,omitempty"`
	Category  string `json:"category"`
	Summary   string `json:"summary"`
	Status    string `json:"status"`
	CreatedAt string `json:"createdAt,omitempty"`
	order     string
}

func (d *deps) serveWorkflowReports(w http.ResponseWriter, r *http.Request, opts pagination.Options) {
	q, ctx := r.URL.Query(), r.Context()
	runID, runErr := strconv.ParseInt(q.Get("run"), 10, 64)
	from, startErr := time.Parse(time.RFC3339Nano, q.Get("from"))
	until, endErr := time.Parse(time.RFC3339Nano, q.Get("until"))
	// The client sends two local midnights, including DST changes.
	if q.Has("run") && (runErr != nil || runID <= 0 || q.Has("from") || q.Has("until")) ||
		!q.Has("run") && (startErr != nil || endErr != nil || !from.Before(until) || until.Sub(from) > 25*time.Hour) {
		writeJSON(w, 400, map[string]string{"error": "expected a positive run or one day [from, until)"})
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if d.objects == nil || !d.sch.ReadAdmitted(report.Kind) {
		writeJSON(w, 503, map[string]string{"error": "reports unavailable"})
		return
	}
	docs, err := d.objects.List(ctx, report.Kind, "")
	if err != nil {
		writeObjErr(w, err)
		return
	}
	visible := visibility(ctx)
	byRun := map[int64][]workflowReport{}
	var first, last int64
	groups := map[string]int{}
	rows := []workflowReport{}
	bugs := 0
	add := func(row workflowReport) {
		groups[row.Workflow]++
		if wf := q.Get("workflow"); wf != "" && wf != row.Workflow {
			return
		}
		if row.Category == "bug" {
			bugs++
		}
		rows = append(rows, row)
	}
	partial := false
	for _, o := range docs {
		if ctx.Err() != nil {
			return
		}
		if o == nil || o.Kind != report.Kind {
			continue
		}
		spec, ok := report.Parse(o.Content)
		if (spec.Run <= 0 && spec.Type != report.TypeDaily) || (runID != 0 && spec.Run != runID) || !visible.design(spec.System) {
			continue
		}
		at, parseErr := time.Parse(time.RFC3339Nano, spec.CreatedAt)
		if runID == 0 && parseErr == nil && (at.Before(from) || !at.Before(until)) {
			continue
		}
		if !ok || (runID == 0 && parseErr != nil) || spec.Type == report.TypeDaily && report.ValidateSpec(spec) != nil {
			partial = true
			continue
		}
		row := workflowReport{Scope: o.Scope, Name: o.Name, Run: spec.Run, System: spec.System, Summary: spec.Summary, Category: reportSpecCategory(spec)}
		if parseErr == nil {
			row.CreatedAt = at.UTC().Format(time.RFC3339Nano)
		}
		rank := "2"
		if spec.Type == report.TypeDaily {
			rank = "0"
			row.Title, row.Stage, row.Outcome, row.Category = spec.Alias, spec.Stage, spec.Outcome, "daily"
		} else if spec.Type == report.TypeBug {
			rank = "1"
		}
		row.order = rank + pagination.Desc(uint64(max(0, at.Unix()))) + pagination.Desc(uint64(at.Nanosecond())) + o.Scope + "\x00" + o.Name
		// A published snapshot can describe multiple runs. Only the day
		// view should include it. Never manufacture an execution receipt.
		if spec.Run == 0 {
			if src := strings.Split(spec.Source, "/"); len(src) == 3 && src[0] == "Workflow" {
				row.Workflow = src[2]
			}
			add(row)
			continue
		}
		byRun[spec.Run] = append(byRun[spec.Run], row)
		if first == 0 || spec.Run < first {
			first = spec.Run
		}
		last = max(last, spec.Run)
	}
	if first > 0 {
		err = d.visitWorkRunRange(ctx, false, first, last, func(run workflow.RunRecord) {
			associated := byRun[run.Run]
			if len(associated) == 0 {
				return
			}
			delete(byRun, run.Run)
			_, system := runScopeSystem(run)
			if system != "" && !visible.system(system) {
				return
			}
			for _, row := range associated {
				row.Workflow = run.Workflow
				row.Status = run.Status
				add(row)
			}
		})
		if err != nil {
			writeObjErr(w, err)
			return
		}
	}
	page, next, more := pagination.Slice(rows, opts, func(row workflowReport) string { return row.order })
	out := map[string]any{"view": "workflow", "groups": groups, "partial": partial || len(byRun) > 0, "total": len(rows), "bugs": bugs}
	opts.Add(out, page, next, more)
	writeJSON(w, 200, out)
}
