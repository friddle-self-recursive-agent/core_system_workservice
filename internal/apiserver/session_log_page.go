package apiserver

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/pagination"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type sessionLogRow struct {
	Kind       string `json:"kind"`
	Scope      string `json:"scope"`
	Name       string `json:"name"`
	Revision   int64  `json:"resourceVersion"`
	Run        int64  `json:"run,omitempty"`
	Node       string `json:"node,omitempty"`
	Workflow   string `json:"workflow,omitempty"`
	Phase      string `json:"phase,omitempty"`
	Status     string `json:"status,omitempty"`
	CapturedAt string `json:"capturedAt,omitempty"`
}

func sessionLogIdentity(name string) (int64, string) {
	var key string
	if strings.HasPrefix(name, "session-raw-run") {
		key = strings.TrimPrefix(name, "session-raw-run")
	} else if strings.HasPrefix(name, "run") {
		key = strings.TrimPrefix(name, "run")
	}
	id, node, ok := strings.Cut(key, "-")
	if !ok {
		return 0, ""
	}
	run, err := strconv.ParseInt(id, 10, 64)
	if err != nil || run <= 0 {
		return 0, ""
	}
	node = strings.TrimPrefix(node, "briefing-")
	node = strings.TrimSuffix(node, "-briefing")
	return run, node
}

// Provide bounded raw-session references without returning the archived conversation.
func (d *deps) serveRunSessionPage(w http.ResponseWriter, r *http.Request, source ObjectSource, scope string, page pagination.Options) {
	meta, err := listMetaOrList(source, r.Context(), schemelib.KindSessionLog, scope)
	if err != nil {
		writeObjErr(w, err)
		return
	}
	q := r.URL.Query()
	runs, err := d.systemRunIDs(r.Context(), q.Get("system"))
	if err != nil {
		writeObjErr(w, err)
		return
	}
	runFilter := strings.TrimPrefix(strings.TrimSpace(q.Get("run")), "#")
	rows := make([]sessionLogRow, 0, len(meta))
	for _, ref := range meta {
		run, node := sessionLogIdentity(ref.Name)
		if runs != nil && !runs[run] {
			continue
		}
		if runFilter != "" && (run == 0 || !strings.Contains(strconv.FormatInt(run, 10), runFilter)) {
			continue
		}
		if pagination.Matches(q.Get("node"), node) && pagination.Matches(q.Get("q"), ref.Name, node) {
			rows = append(rows, sessionLogRow{Kind: ref.Kind, Scope: ref.Scope, Name: ref.Name, Revision: ref.ResourceVersion, Run: run, Node: node})
		}
	}
	count := len(rows)
	rows, next, more := pagination.Slice(rows, page, func(row sessionLogRow) string {
		return pagination.Desc(uint64(row.Run)) + "\x00" + row.Scope + "\x00" + row.Name
	})
	for i := range rows {
		row := &rows[i]
		obj, err := source.Get(r.Context(), schemelib.KindSessionLog, row.Scope, row.Name)
		if err != nil || obj == nil {
			continue
		}
		var doc schemelib.SpecDocument[schemelib.SessionLogSpec]
		if yaml.Unmarshal(obj.Content, &doc) == nil {
			row.Workflow, row.Phase, row.Status, row.CapturedAt = doc.Spec.Workflow, doc.Spec.Phase, doc.Spec.Status, doc.Spec.CapturedAt
			if doc.Spec.Node != "" {
				row.Node = doc.Spec.Node
			}
		}
	}
	out := map[string]any{"count": count, "objects": rows}
	page.Add(out, rows, next, more)
	writeJSON(w, http.StatusOK, out)
}
