package collector

import (
	"slices"
	"time"
)

// CloseDiagnosis closes the attempt only. A quiet period is no evidence that
// missing access, source material or a repair interface has become available.
func (i *Incident) CloseDiagnosis(reason string, run int64, now time.Time) {
	i.Open = false
	i.ClosedReason, i.ClosedRun, i.ClosedAt = reason, run, now
}

// GateDiagnosis runs before publication. The sampling contract only includes
// metadata, so an unbound fallback cannot read a log or a repository. Keep
// the ticket observable, without fabricating an event, run or recovery.
func (p Policy) GateDiagnosis(s Source, o Observation, prev Incident, d *Decision, now time.Time) bool {
	if d.Route == "" || s.Mode != "sample" || p.Environments[s.Environment].Class == "production" {
		return false
	}
	revision := d.Incident.ActionRevision
	missing := d.Route == "code" && slices.Contains(p.Filter.DiagnosticRules, o.Rule) && revision == "unbound"
	// Review and delivery can both be configured. Let the workflow resolve
	// their precedence instead of treating two distinct lanes as missing.
	if missing {
		for _, a := range p.Adapters {
			if a.Source == s.Name && a.Route == d.Route {
				if _, n := p.MatchAdapters(s.Name, d.Route, a.Workflow, o); n > 0 {
					missing = false
					break
				}
			}
		}
	}
	unchanged := prev.ClosedReason != "" && prev.ActionRevision == revision && (revision != "unbound" || missing)
	if !missing && !unchanged {
		if prev.ClosedReason != "" && !o.At.After(prev.LastObserved) {
			d.Route, d.Incident = "", prev
			return true
		}
		d.Incident.DiagnosticTarget = ""
		d.Incident.ClosedReason, d.Incident.ClosedRun, d.Incident.ClosedAt = "", 0, time.Time{}
		return false
	}
	if prev.Ticket == "" {
		prev.Ticket = d.Incident.Ticket
	}
	if prev.ClosedReason == "" || !unchanged {
		prev.CloseDiagnosis("missing-evidence-binding", 0, now)
	}
	if o.At.After(prev.LastObserved) {
		prev.HeldObservations++
		prev.LastObserved = o.At
	}
	prev.DiagnosticTarget = o.Environment + "/" + o.Namespace + "/" + o.Service + " · " + o.Rule
	prev.Source, prev.ActionRevision = s.Name, revision
	d.Route, d.Incident = "", prev
	return true
}

// Retain closed tickets while observations continue, even if they have never
// had a dispatch. Retention after the last observation stays policy controlled.
func (i Incident) RetentionAnchor() time.Time {
	if i.LastObserved.After(i.Dispatched) {
		return i.LastObserved
	}
	return i.Dispatched
}
