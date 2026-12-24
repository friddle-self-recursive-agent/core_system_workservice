// Package humanattention identifies decisions independently of the channel
// that announced them. The same approval may have a live gate and an event.
package humanattention

import (
	"strconv"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type Action struct {
	EventID  string `json:"eventId,omitempty"`
	Key      string `json:"key"`
	Run      int64  `json:"run,omitempty"`
	Workflow string `json:"workflow,omitempty"`
	Scope    string `json:"scope,omitempty"`
	Name     string `json:"name,omitempty"`
	Kind     string `json:"kind,omitempty"`
	Title    string `json:"title,omitempty"`
	Link     string `json:"link,omitempty"`
}
type Projection struct {
	Items   []Action
	Classes map[string]int
	Rows    []flowbind.InboxRow
}

func GateNumber(key string) (string, bool) {
	run, ok := workflow.RunOfApprovalNeededDedup(key)
	if !ok {
		return "", false
	}
	return strconv.FormatInt(run, 10), true
}
func GateKey(name string, run int64) string {
	return "run|" + name + "#" + strconv.FormatInt(run, 10)
}

func Project(rows []flowbind.InboxRow, events []opslog.EventLog) Projection {
	live := map[int64]bool{}
	eventRun := map[string]int64{}
	decided := map[int64]time.Time{}
	requests := map[int64]time.Time{}
	for _, row := range rows {
		if row.Run > 0 {
			live[row.Run] = true
		}
	}
	for _, e := range events {
		run := e.Run
		if run <= 0 {
			run, _ = workflow.RunOfApprovalNeededDedup(e.DedupKey)
		}
		if run <= 0 {
			continue
		}
		if e.Type == schemelib.EventTypeApprovalNeeded && e.EventID != "" {
			eventRun[e.EventID] = run
			if e.Ts.After(requests[run]) {
				requests[run] = e.Ts
			}
		}
		if (e.Type == schemelib.EventTypeApprovalGranted || e.Type == schemelib.EventTypeApprovalRejected) && e.Ts.After(decided[run]) {
			decided[run] = e.Ts
		}
	}
	out := Projection{Items: []Action{}, Classes: map[string]int{}, Rows: []flowbind.InboxRow{}}
	seen := map[string]bool{}
	for _, row := range rows {
		scope := row.Scope
		if scope == "" {
			scope = "global"
		}
		a := Action{EventID: row.EventID, Key: row.Key, Run: row.Run, Scope: scope, Name: row.Name, Kind: row.Kind, Title: row.Digest, Link: row.Link}
		switch {
		case row.Run > 0:
			at, _ := time.Parse(time.RFC3339Nano, row.At)
			if requests[row.Run].After(at) {
				at = requests[row.Run]
			}
			if !at.IsZero() && !decided[row.Run].Before(at) {
				continue
			}
			a.Workflow = row.Name
			a.Key = GateKey(row.Name, row.Run)
		case row.Key != "":
		case row.Class == flowbind.InboxClassDocReview:
			a.Key = "draft|" + row.Kind + "|" + scope + "|" + row.Name
		case row.Class == flowbind.InboxClassProposal:
			a.Key = "proposal|" + scope + "|" + row.Name
		case row.Class == flowbind.InboxClassApprovalNeeded:
			if run := eventRun[row.EventID]; run > 0 {
				if live[run] {
					continue
				}
				at, err := time.Parse(time.RFC3339Nano, row.At)
				if err == nil && !decided[run].IsZero() && !decided[run].Before(at) {
					continue
				}
			}
			a.Key = "ev|" + row.EventID
			if row.EventID == "" {
				a.Key = "dispatch|" + scope + "|" + row.Kind + "|" + row.Name
			}
		default:
			continue
		}
		if seen[a.Key] {
			continue
		}
		seen[a.Key] = true
		row.Key = a.Key
		out.Items = append(out.Items, a)
		out.Classes[row.Class]++
		out.Rows = append(out.Rows, row)
	}
	return out
}

// PendingNotification matches a gate by run, not the original trigger's event
// ID. Other requests use their event ID or the canonical proposal identity.
func PendingNotification(items []Action, rec workflow.DeliveryRecord, involved string) bool {
	run, gate := workflow.RunOfApprovalNeededDedup(rec.DedupKey)
	for _, item := range items {
		if gate {
			if item.Run == run {
				return true
			}
			continue
		}
		if rec.EventID != "" && item.EventID == rec.EventID {
			return true
		}
		if item.Kind == schemelib.KindProposal && involved == "Proposal/"+item.Scope+"/"+item.Name {
			return true
		}
	}
	return false
}
