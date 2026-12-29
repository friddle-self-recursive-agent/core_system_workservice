package apiserver

import (
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/pagination"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/report"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type workReport struct {
	workFields
	Kind            string                  `json:"kind"`
	Scope           string                  `json:"scope"`
	Name            string                  `json:"name"`
	ResourceVersion int64                   `json:"resourceVersion,omitempty"`
	Alias           string                  `json:"alias,omitempty"`
	Title           string                  `json:"title,omitempty"`
	Summary         string                  `json:"summary,omitempty"`
	Target          string                  `json:"target,omitempty"`
	Run             int64                   `json:"run,omitempty"`
	Workflow        string                  `json:"workflow,omitempty"`
	Status          string                  `json:"status,omitempty"`
	StartedAt       any                     `json:"startedAt,omitempty"`
	Success         bool                    `json:"success,omitempty"`
	Verified        bool                    `json:"verified,omitempty"`
	Verification    string                  `json:"verification,omitempty"`
	Checks          []string                `json:"checks,omitempty"`
	Unit            string                  `json:"unit,omitempty"`
	Stage           string                  `json:"stage,omitempty"`
	Commits         []workflow.RunCommitRef `json:"commits,omitempty"`
	Issues          []workflow.RunIssueRef  `json:"issues,omitempty"`
	Artifacts       []string                `json:"artifacts,omitempty"`
}

func reportCategory(kind string) string {
	switch kind {
	case "BugDoc":
		return "bug"
	case schemelib.KindDocumentDiff, "CodeDiffReport", "DriftReport":
		return "diff"
	case schemelib.KindAcceptanceDoc, schemelib.KindVerifyReport:
		return "verification"
	case schemelib.KindWorkflowPlan, "PlanDoc":
		return "plan"
	default:
		return "other"
	}
}

func reportSpecCategory(spec report.Spec) string {
	switch spec.Type {
	case report.TypeDiff:
		return "diff"
	case report.TypeBug:
		return "bug"
	case report.TypeAcceptance, report.TypePrecheck:
		return "verification"
	case report.TypeState, report.TypeConvergence, report.TypeStage, report.TypeAssistant, report.TypeStatus:
		return "run"
	default:
		return "other"
	}
}
func runReport(run workflow.RunRecord) workReport {
	scope, system := runScopeSystem(run)
	row := workReport{Kind: "Run", Scope: scope, Name: strconv.FormatInt(run.Run, 10), Run: run.Run, Workflow: run.Workflow,
		Title: run.Title, Target: run.Involved, Status: run.Status, StartedAt: formatRunStartedAt(run.StartedAt),
		Success: slices.Contains([]string{"converged", "ok", "success", "done"}, run.Status)}
	row.System = system
	row.Category = "run"
	row.Tags = []string{"workflow:" + run.Workflow}
	if run.Type != "" {
		row.Tags = append(row.Tags, "event:"+run.Type)
	}
	if run.Delivery != nil {
		row.Unit = run.Delivery.Unit.Name
		row.Stage = run.Delivery.Stage
	}
	// Limit individual previews. The run link carries the complete evidence.
	for _, c := range run.Relations.Commits[:min(len(run.Relations.Commits), 6)] {
		row.Commits = append(row.Commits, workflow.RunCommitRef{SHA: c.SHA, Short: c.Short, Repo: c.Repo, Message: c.Message, URL: c.URL})
	}
	for _, i := range run.Relations.Issues[:min(len(run.Relations.Issues), 6)] {
		row.Issues = append(row.Issues, workflow.RunIssueRef{Repo: i.Repo, Number: i.Number, Key: i.Key, Title: i.Title, URL: i.URL, Action: i.Action})
	}
	if v := run.Verify; v != nil {
		row.Verified = v.OK && v.PassChecks > 0 && v.ErrorFindings == 0 && v.Unbound == 0
		row.Verification = "missing"
		if row.Verified {
			row.Verification = "passed"
		} else if !v.OK || v.ErrorFindings > 0 || v.Unbound > 0 {
			row.Verification = "blocked"
		}
		for _, check := range v.Findings {
			if len(row.Checks) >= 8 {
				break
			}
			row.Checks = append(row.Checks, check.Severity+" · "+check.Rule)
		}
	}
	return row
}

func (d *deps) serveWorkReports(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if !q.Has("limit") {
		q.Set("limit", "25")
	}
	opts, err := pagination.Parse(q, "work-reports")
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	if q.Get("view") == "workflow" {
		d.serveWorkflowReports(w, r, opts)
		return
	}
	ctx := r.Context()
	runs := map[int64]*workReport{}
	byArtifact := map[string]int64{}
	err = d.visitWorkRuns(ctx, false, func(run workflow.RunRecord) {
		row := runReport(run)
		runs[row.Run] = &row
		for _, a := range run.NodeArtifacts {
			key := a.Kind + "/" + workValue(a.Scope, "global") + "/" + a.Name
			byArtifact[key] = max(byArtifact[key], run.Run)
		}
	})
	if err != nil {
		writeObjErr(w, err)
		return
	}
	scopeFilters := r.URL.Query()
	scopeFilters.Del("category")
	facets := workFacets{}
	kinds, totals := map[string]int{}, map[string]int{}
	systems := workFacets{}
	rows := []workReport{}
	owner := d.workOwner(ctx)
	add := func(row workReport) {
		row.System = owner(row.System)
		facets.add(row.Scope, row.workFields)
		if !row.matches(scopeFilters, row.Scope) || !pagination.Matches(q.Get("q"), row.Name, row.Alias, row.Title, row.Summary, row.Workflow, row.Unit, row.Target, row.Status, row.System, strings.Join(row.Tags, " ")) {
			return
		}
		kinds[row.Kind]++
		totals[row.Category]++
		if row.System != "" {
			systems.count(row.System, row.Category)
		}
		if row.Success {
			totals["success"]++
		}
		if row.Verified {
			totals["verified"]++
		}
		developed := len(row.Commits) > 0 || row.Stage == "development"
		if developed {
			totals["development"]++
		}
		if category := q.Get("category"); category != "" && category != row.Category {
			return
		}
		if kind := q.Get("kind"); kind != "" && kind != row.Kind {
			return
		}
		switch q.Get("result") {
		case "success":
			if !row.Success {
				return
			}
		case "verified":
			if !row.Verified {
				return
			}
		case "development":
			if !developed {
				return
			}
		}
		rows = append(rows, row)
	}
	partial := false
	if d.objects != nil {
		names := map[string]bool{}
		for _, typ := range d.sch.ListDocTypes() {
			if typ.IsRuntimeDoc() || typ.Category == "audit" {
				names[typ.Name] = true
			}
		}
		if d.sch.ReadAdmitted(schemelib.KindVerifyReport) {
			names[schemelib.KindVerifyReport] = true
		}
		if d.sch.ReadAdmitted(schemelib.KindReport) {
			names[schemelib.KindReport] = true
		}
		for _, kind := range slices.Sorted(maps.Keys(names)) {
			if slices.Contains([]string{"DesignDoc", schemelib.KindProposal, schemelib.KindSessionLog, "Secret", "AttentionReport", "Event"}, kind) {
				continue
			}
			objs, err := d.objects.List(ctx, kind, "")
			if err != nil {
				partial = true
				continue
			}
			for _, o := range objs {
				if ctx.Err() != nil {
					return
				}
				if o.Kind == schemelib.KindVerifyReport && o.Name == "builtin-verify-report" {
					continue
				}
				meta, m := workMetadata(o.Kind, o.Scope, o.Content)
				meta.Category = reportCategory(o.Kind)
				ref := o.Kind + "/" + o.Scope + "/" + o.Name
				row := workReport{workFields: meta, Kind: o.Kind, Scope: o.Scope, Name: o.Name, ResourceVersion: o.ResourceVersion,
					Title: m.title, Summary: m.summary, Target: m.target, Run: int64(m.run)}
				if o.Kind == schemelib.KindReport {
					if spec, ok := report.Parse(o.Content); ok {
						row.Alias = spec.Alias
						row.Title = spec.Alias
						row.Summary = spec.Summary
						row.Target = spec.Target
						if spec.Run > 0 {
							row.Run = spec.Run
						}
						row.System = workValue(spec.System, row.System)
						row.Category = reportSpecCategory(spec)
						row.Stage = spec.Stage
						row.Status = spec.Outcome
						if spec.Action != "" && spec.Action != "stage:"+spec.Outcome {
							row.Unit = spec.Action
						}
						if spec.Type != "" {
							tag := "report:" + strings.ToLower(spec.Type)
							if !slices.Contains(row.Tags, tag) {
								row.Tags = append(row.Tags, tag)
							}
						}
					}
				}
				if row.Run == 0 {
					row.Run = byArtifact[ref]
				}
				if run := runs[row.Run]; run != nil {
					row.Workflow = run.Workflow
					row.System = workValue(row.System, run.System)
					run.System = workValue(run.System, row.System)
					run.Tags = reportTags(run.Tags, row.Tags...)
					if len(run.Artifacts) < 10 {
						run.Artifacts = append(run.Artifacts, ref)
					}
				}
				add(row)
			}
		}
	}
	for _, run := range runs {
		if terminalRunStatus(run.Status) {
			slices.Sort(run.Tags)
			slices.Sort(run.Artifacts)
			add(*run)
		}
	}
	page, next, more := pagination.Slice(rows, opts, func(row workReport) string {
		rank := "1"
		if row.Kind == "Run" {
			rank = "0"
		}
		return pagination.Desc(uint64(max(0, row.Run))) + rank + row.Kind + "\x00" + row.Scope + "\x00" + row.Name
	})
	payload := map[string]any{"total": len(rows), "totals": totals, "facets": facets, "systems": systems, "kindCounts": kinds, "partial": partial}
	opts.Add(payload, page, next, more)
	writeJSON(w, 200, payload)
}
