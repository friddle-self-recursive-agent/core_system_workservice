package apiserver

import (
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/humanattention"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func (ms *mentionSearch) logOwner(view *mentionView, obj *repository.Object) (string, bool) {
	id, _ := sessionLogIdentity(obj.Name)
	if id == 0 {
		return workSystem(obj.Scope, ""), true
	}
	return ms.runOwner(view, id)
}

func (ms *mentionSearch) runOwner(view *mentionView, id int64) (string, bool) {
	if view.owners == nil {
		run, ok := findRunForTrace(ms.d.runs, ms.d.o.runStore, id)
		if !ok {
			return "", visibility(view.ctx) == nil
		}
		_, system := runScopeSystem(run)
		return view.f.canonical(system), true
	}
	owner, ok := view.owners[id]
	return owner, ok || visibility(view.ctx) == nil
}
func (ms *mentionSearch) runs(view *mentionView) ([]mention, error) {
	d := ms.d
	view.owners = map[int64]string{}
	var items []mention
	err := d.visitWorkRuns(view.ctx, true, func(run workflow.RunRecord) {
		_, system := runScopeSystem(run)
		view.owners[run.Run] = view.f.canonical(system)
		items = append(items, view.runRows(run)...)
	})

	return items, err
}

// Keep run/session identifiers and human-readable status only. Never copy a
// worker's environment, command line, credentials or raw provider payload.
func (view *mentionView) runRows(run workflow.RunRecord) []mention {
	v := visibility(view.ctx)
	var items []mention
	add := view.collect(&items, run.Run)
	_, system := runScopeSystem(run)
	system = view.f.canonical(system)

	if run.Run <= 0 || system != "" && !v.system(system) || system == "" && v != nil && !v.scopes["core"] {
		return items
	}
	id := strconv.FormatInt(run.Run, 10)
	title := strings.TrimSpace(fmt.Sprintf("#%s %s %s %s %s", id, run.Workflow, run.Status, run.Phase, run.Title))
	add("Run", run.Workflow, id, title, system)
	if v != nil && !v.scopes["core"] {
		return items
	}
	seen := map[string]bool{}
	for _, raw := range run.RawSessions {
		if !seen[raw.SessionID] {
			add("WorkSession", "run-"+id, raw.SessionID, title+" "+raw.Node, system)
			seen[raw.SessionID] = true
		}
	}
	if !seen[run.SessionID] {
		add("WorkSession", "run-"+id, run.SessionID, title+" "+run.Agent, system)
	}

	return items
}
func resolveSummary(items []mention, ref string) (mention, string, string) {
	for _, row := range items {
		if row.Ref == ref {
			return row, row.Title, fmt.Sprintf("%x", sha256.Sum256([]byte(row.Title)))
		}
	}
	return mention{}, "", ""
}
func (ms *mentionSearch) lookupRun(rawID string) (workflow.RunRecord, bool) {
	n, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || n <= 0 {
		return workflow.RunRecord{}, false
	}
	return findRunForTrace(ms.d.runs, ms.d.o.runStore, n)
}
func (ms *mentionSearch) readRun(view *mentionView, ref string) (mention, string, string) {
	_, _, id, err := sessionpolicy.Split(ref)
	if err != nil {
		return mention{}, "", ""
	}
	run, ok := ms.lookupRun(id)
	if !ok {
		return mention{}, "", ""
	}
	return resolveSummary(view.runRows(run), ref)
}
func (ms *mentionSearch) readSession(view *mentionView, ref string) (mention, string, string) {
	id, _, _ := strings.Cut(strings.TrimPrefix(ref, "WorkSession/run-"), "/")
	run, ok := ms.lookupRun(id)
	if !ok {
		return mention{}, "", ""
	}
	m, body, rev := resolveSummary(view.runRows(run), ref)
	if m.Ref == "" {
		return mention{}, "", ""
	}
	for _, raw := range run.RawSessions {
		if raw.SessionID != m.Name || raw.DocKind != schemelib.KindSessionLog {
			continue
		}
		if number, _ := sessionLogIdentity(raw.DocName); number != run.Run {
			continue
		}
		_, log, version := ms.readObject(view, raw.DocKind+"/"+raw.DocScope+"/"+raw.DocName)
		if log != "" {
			return m, body + "\n" + log, version
		}
	}
	return m, body, rev
}

func (ms *mentionSearch) readApproval(view *mentionView, ref string) (mention, string, string) {
	rows, err := ms.approvals(view)
	if err != nil {
		return mention{}, "", ""
	}
	return resolveSummary(rows, ref)
}
func (ms *mentionSearch) approvals(view *mentionView) ([]mention, error) {
	ctx, f, d, v := view.ctx, view.f, ms.d, visibility(view.ctx)
	var items []mention
	add := view.collect(&items, 0)
	visible := func(kind, scope, name string, run int64) (string, bool) {
		if !v.visible(kind, scope, name) || kind == "Secret" {
			return "", false
		}
		if repository.ScopedRuntimeObject(kind, scope) && !repository.DocumentAllowed(ctx, scope, "read") {
			return "", false
		}
		if run != 0 {
			return ms.runOwner(view, run)
		}
		owner := f.canonical(workSystem(scope, kind+"/"+scope+"/"+name))
		return owner, owner != "" && v.system(owner) || v == nil || v.read("global")
	}
	if d.o.inbox != nil {
		box := inboxPayload(d.objects, d.drafts, d.o.inbox, d.o.eventLog, d.runs, d.o.runStore)
		ap, _ := box["approvals"].(map[string]any)
		rows, _ := ap["items"].([]humanattention.Action)
		for _, a := range rows {
			if system, ok := visible(a.Kind, a.Scope, a.Name, a.Run); ok {
				add("Approval", "pending", a.Key, "待审批 "+a.Title+" "+a.Workflow+" "+a.Name, system)
			}
		}
	}
	if d.o.approval != nil {
		for offset := 0; ; offset += opslog.MaxApplyLimit {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			rows, err := d.o.approval.QueryApprovals(opslog.ApprovalQuery{Limit: opslog.MaxApplyLimit, Offset: offset})
			if err != nil {
				return nil, err
			}
			for _, a := range rows {
				kind, scope, name, err := sessionpolicy.Split(a.Obj)
				if err != nil && v != nil {
					continue
				}
				if system, ok := visible(kind, scope, name, 0); ok {
					add("Approval", "decision", strconv.FormatInt(a.Ts.UnixNano(), 10)+"/"+a.ApprovalID, a.Decision+" "+a.Obj+" "+a.ReasonRef, system)
				}
			}
			if len(rows) < opslog.MaxApplyLimit {
				break
			}
		}
	}
	return items, nil
}

func (view *mentionView) collect(items *[]mention, recent int64) func(string, string, string, string, string) {
	f, v := view.f, visibility(view.ctx)
	return func(kind, scope, name, title, system string) {
		if name == "" || system != "" && !v.system(system) {
			return
		}
		m := mention{recent: recent, Kind: kind, Scope: scope, Name: name, Ref: kind + "/" + scope + "/" + name,
			Title: truncateRunes(workflow.RedactSecrets(title), 250), System: system}
		if system != "" {
			m.Systems = f.subtree(system)
		}
		*items = append(*items, m)
	}
}
