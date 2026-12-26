package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/report"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// reportWriterOf returns a write-capable repository view, or nil for read-only
// object faces used by tests.
func reportWriterOf(objects ObjectSource) report.Writer {
	if w, ok := objects.(report.Writer); ok {
		return w
	}
	return nil
}

func appendUniqueRef(list []string, refs ...string) []string {
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		found := false
		for _, existing := range list {
			if existing == ref {
				found = true
				break
			}
		}
		if !found {
			list = append(list, ref)
		}
	}
	return list
}

// recordReport persists a runtime report and returns its reference. Report
// persistence is best-effort for lifecycle evidence: a read-only or older
// repository never fails the primary state transition because of it.
func (l *systemLifecycle) recordReport(ctx context.Context, spec report.Spec) string {
	writer := reportWriterOf(l.objects)
	if writer == nil {
		return ""
	}
	ref, err := report.Record(ctx, writer, spec)
	if err != nil {
		log.Printf("apiserver: 运行时报告记录失败（%s）: %v", spec.Type, err)
		return ""
	}
	return ref
}

func (l *systemLifecycle) stateReport(ctx context.Context, system, target, action, revision, loop, outcome, summary string, evidence ...string) string {
	return l.recordReport(ctx, report.Spec{
		Type: report.TypeState, System: system, Target: target, Action: action,
		Revision: revision, Loop: loop, Outcome: outcome, Summary: summary, Evidence: evidence,
	})
}

// reportEventRef returns the runtime report reference associated with an
// incoming SystemChannel event.
func reportEventRef(e eventbus.Event) string {
	kind, _, _ := strings.Cut(e.Involved, "/")
	switch kind {
	case report.Kind:
		return e.Involved
	case "DesignDoc", schemelib.KindDoc:
		switch e.Action {
		case "create", "update", "import", "":
			if e.Revision != "" {
				return report.RefForDiff(e.Involved, e.Revision)
			}
		case "active", "reference", "disable", "enable":
			// status/lifecycle events carry no content diff, the state report
			// records the trigger.
		}
	}
	return ""
}

// reportSystems resolves affected system names for a runtime report.
func reportSystems(g *lc.Graph, spec report.Spec) []string {
	if system := strings.TrimSpace(spec.System); system != "" {
		return []string{system}
	}
	target := spec.Target
	if target == "" {
		target = spec.Source
	}
	if strings.HasPrefix(target, "systems/") {
		if name, _, _ := strings.Cut(strings.TrimPrefix(target, "systems/"), "/"); name != "" {
			return []string{name}
		}
	}
	if i := strings.Index(target, "/systems/"); i >= 0 {
		if name, _, _ := strings.Cut(target[i+len("/systems/"):], "/"); name != "" {
			return []string{name}
		}
	}
	if strings.HasPrefix(target, "ServiceDesc/") {
		parts := strings.Split(target, "/")
		if len(parts) >= 2 && parts[1] != "" {
			return []string{parts[len(parts)-1]}
		}
	}
	return nil
}

// attachReportToPlan appends a report reference to an existing ChangePlan.
func (l *systemLifecycle) attachReportToPlan(ctx context.Context, planRef, reportRef string) {
	repo, ok := l.objects.(repository.Repository)
	name, ok2 := reportRef, true
	if !ok || !ok2 || name == "" || planRef == "" {
		return
	}
	parts := strings.Split(planRef, "/")
	if len(parts) != 3 || parts[0] != "ChangePlan" {
		return
	}
	obj, err := repo.Get(ctx, parts[0], parts[1], parts[2])
	if err != nil || obj == nil {
		return
	}
	p, err := lc.ReadPlan(obj)
	if err != nil {
		return
	}
	p.Reports = appendUniqueRef(p.Reports, reportRef)
	if _, _, err := repo.Write(ctx, p.Record(obj.Scope, obj.ResourceVersion), "system-channel", reportRef); err != nil && !errors.Is(err, repository.ErrNotFound) {
		log.Printf("apiserver: 报告关联计划失败 %s: %v", reportRef, err)
	}
}

// attachPlanReport handles evidence-only reports that name a plan.
func (l *systemLifecycle) attachPlanReport(ctx context.Context, spec report.Spec, reportRef string) bool {
	if spec.Plan != "" {
		l.attachReportToPlan(ctx, spec.Plan, reportRef)
		return true
	}
	return false
}

// drivingReport reports whether a report type changes system state (creates or
// queues a ChangePlan) rather than only attaching evidence.
func drivingReport(t string) bool {
	return t == report.TypeDiff || t == report.TypeBug
}

func appendUniqueString(list []string, item string) []string {
	item = strings.TrimSpace(item)
	if item == "" {
		return list
	}
	for _, existing := range list {
		if existing == item {
			return list
		}
	}
	return append(list, item)
}

// reportIntake records a generic runtime report and lets state-driving report
// types (DiffReport/BugReport) enter the deterministic ChangePlan flow.
func (l *systemLifecycle) reportIntake(w http.ResponseWriter, r *http.Request) {
	var spec report.Spec
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	if dec.Decode(&spec) != nil {
		writeJSON(w, 400, lc.Map{"error": "无效的报告请求"})
		return
	}
	if err := report.ValidateSpec(spec); err != nil {
		writeJSON(w, 400, lc.Map{"error": err.Error()})
		return
	}
	sub := subjectFrom(r, nil)
	if sub == nil || sub.ID() == "anonymous" {
		writeJSON(w, 403, lc.Map{"error": "需要已认证主体"})
		return
	}
	ctx := repository.WithDocumentAccess(r.Context(), sub.ID(), func(_, a string) bool { return a == "read" || a == "write" })
	writer := reportWriterOf(l.objects)
	if writer == nil {
		writeJSON(w, 503, lc.Map{"error": "对象库不可写"})
		return
	}
	ref, err := report.Record(ctx, writer, spec)
	if err != nil {
		writeJSON(w, 400, lc.Map{"error": err.Error()})
		return
	}
	planRef := ""
	if drivingReport(spec.Type) || spec.Plan != "" {
		ctx := repository.WithDocumentAccess(ctx, "system-report", func(_, a string) bool { return a == "read" || a == "write" })
		l.mu.Lock()
		if g, gerr := l.graph(ctx); gerr == nil {
			ev := eventbus.Event{Type: schemelib.EventTypeSystemChannel, Source: "report", Involved: ref, Action: "report", Revision: spec.Revision, Ref: ref}
			planRef = l.planInput(ctx, g, ev)
		}
		l.mu.Unlock()
	}
	writeJSON(w, 200, lc.Map{"ok": true, "report": ref, "changePlan": planRef})
}

// schedule triggers one deterministic admission tick for waiting systems.
func (l *systemLifecycle) schedule(w http.ResponseWriter, r *http.Request) {
	if !l.admin(r) {
		writeJSON(w, 403, lc.Map{"error": "需要系统管理权限"})
		return
	}
	promoted, err := l.scheduleWaiting(l.context(r))
	if err != nil {
		writeJSON(w, 500, lc.Map{"error": err.Error()})
		return
	}
	if promoted == nil {
		promoted = []string{}
	}
	writeJSON(w, 200, lc.Map{"promoted": promoted})
}
