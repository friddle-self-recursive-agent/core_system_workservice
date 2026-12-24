package apiserver

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/humanattention"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type workflowPlanDoc struct{ Spec schemelib.WorkflowPlanSpec }

var probeSource = regexp.MustCompile(`(?i)(^|[:/])(core/probe($|:)|probe:(ui|verify|self[- ]?test)\b)`)
var bindReason = regexp.MustCompile(`(?i)needs-friddle|judge:\s*bind|@friddle`)

// Use the newest plan only. A previous scan must never resurrect a resolved request.
func attentionRequests(objects ObjectSource, log EventLogFace, events []opslog.EventLog) []flowbind.InboxRow {
	if objects == nil {
		return nil
	}
	var rows []flowbind.InboxRow
	ctx := context.Background()
	requests, _ := objects.List(ctx, "AgentAuthReq", "")
	for _, o := range requests {
		if o == nil || o.Kind != "AgentAuthReq" || o.Name == "" {
			continue
		}
		var doc struct {
			Spec   struct{ Status, Title string }
			Status string
		}
		if yaml.Unmarshal(o.Content, &doc) != nil {
			continue
		}
		status := strings.ToLower(doc.Spec.Status)
		if status == "" {
			status = strings.ToLower(doc.Status)
		}
		if status != "" && status != "pending" && status != "submitted" {
			continue
		}
		scope := o.Scope
		if scope == "" {
			scope = "global"
		}
		rows = append(rows, flowbind.InboxRow{Key: "authreq|" + scope + "|" + o.Name, Class: flowbind.InboxClassApprovalNeeded, Kind: o.Kind, Scope: scope, Name: o.Name, Digest: doc.Spec.Title, Link: "#/approvals"})
	}
	plans, _ := objects.List(ctx, schemelib.KindWorkflowPlan, "")
	var latest *repository.Object
	var number int64
	for _, p := range plans {
		if p == nil || p.Kind != schemelib.KindWorkflowPlan || !strings.HasPrefix(p.Name, "plan-run") {
			continue
		}
		if n, err := strconv.ParseInt(strings.TrimPrefix(p.Name, "plan-run"), 10, 64); err == nil && n > number {
			number, latest = n, p
		}
	}
	if latest == nil {
		return rows
	}
	var doc workflowPlanDoc
	if yaml.Unmarshal(latest.Content, &doc) != nil {
		return rows
	}
	decided := map[string]bool{}
	for _, ev := range events {
		decided[ev.DedupKey] = true
	}
	for _, it := range doc.Spec.Items {
		if it.Action != "defer" || it.Key == "" || !bindReason.MatchString(it.Reason) {
			continue
		}
		prefix := "console-bind-decision:" + latest.Name + ":" + it.Key + ":"
		// A binding may outlive the recent event window. Use the indexed
		// decision key so it cannot return when the window rolls over.
		for _, key := range []string{prefix + "approve", prefix + "reject"} {
			if log != nil && !decided[key] {
				es, err := log.QueryEvents(opslog.EventQuery{DedupKey: key, Limit: 1})
				if err == nil && len(es) > 0 && es[0].DedupKey == key {
					decided[key] = true
				}
			}
		}
		if decided[prefix+"approve"] || decided[prefix+"reject"] {
			continue
		}
		rows = append(rows, flowbind.InboxRow{Key: "bind|" + latest.Name + "|" + it.Key, Class: flowbind.InboxClassApprovalNeeded, Kind: schemelib.KindWorkflowPlan, Name: latest.Name, Scope: latest.Scope, Digest: it.Title, Link: "#/approvals"})
	}
	return rows
}

// PendingNotification is the outbound reader of the same projection used by
// /inbox. A non-gate event can be queued before its event-log write commits.
func PendingNotification(objects ObjectSource, drafts DraftStaging, face InboxFace, log EventLogFace, runs RunFace, store RunRecordStore, rec workflow.DeliveryRecord) bool {
	var involved string
	if _, gate := workflow.RunOfApprovalNeededDedup(rec.DedupKey); !gate {
		if rec.EventID == "" {
			return true
		}
		events, err := log.QueryEvents(opslog.EventQuery{EventID: rec.EventID, Limit: 1})
		if err != nil || len(events) == 0 {
			return true
		}
		involved = events[0].Involved
	}
	payload := inboxPayload(objects, drafts, face, log, runs, store)
	items := payload["approvals"].(map[string]any)["items"].([]humanattention.Action)
	return humanattention.PendingNotification(items, rec, involved)
}
