package apiserver

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type contextEvidence struct {
	Ref       string `json:"ref"`
	Revision  string `json:"revision,omitempty"`
	Hash      string `json:"sha256"`
	Delivered string `json:"deliveredSHA256"`
	View      string `json:"view"`
	Read      bool   `json:"read"`
	Cited     bool   `json:"cited"`
	Why       string `json:"why"`
}

// Never return raw prompts, selectors, pending lessons, session or partition
// identifiers. A verified run alone says nothing about an individual source.
func (d *deps) runContext(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	no, err := strconv.ParseInt(r.PathValue("run"), 10, 64)
	node, attempt := r.URL.Query().Get("node"), r.URL.Query().Get("attempt")
	if err != nil || no < 1 || node == "" || attempt == "" || len(node) > 256 || len(attempt) > 128 {
		writeJSON(w, 400, map[string]string{"error": "需要运行号、节点和派发轮次"})
		return
	}
	run, found := findRunForTrace(d.runs, d.o.runStore, no)
	_, system := runScopeSystem(run)
	v := visibility(r.Context())
	if !found || !v.design(system) || repository.DocumentActor(r.Context()) == "" || d.o.sessionLibrary == nil {
		http.NotFound(w, r)
		return
	}
	a := d.o.sessionLibrary.Attempt(no, node, attempt)
	if a == nil || a.Plan != run.Involved || a.Input != "" && (run.Delivery == nil || a.Input != run.Delivery.Digest || a.Unit != run.Delivery.Unit.Name) {
		http.NotFound(w, r)
		return
	}
	items := []contextEvidence{}
	for _, entry := range a.Manifest {
		if !d.evidenceVisible(r, entry) {
			continue
		}
		items = append(items, contextEvidence{Ref: entry.Ref, Revision: entry.Revision, Hash: entry.Hash, Delivered: entry.Digest, View: entry.View, Read: slices.Contains(a.Reads, entry.Ref), Cited: slices.Contains(a.Citations, entry.Ref), Why: "工作模板已下发"})
	}
	writeJSON(w, 200, map[string]any{"run": no, "node": node, "attempt": attempt, "items": items, "attemptVerified": a.Verified})
}

func (d *deps) evidenceVisible(r *http.Request, m workcontext.Entry) bool {
	kind, tail, ok := strings.Cut(m.Ref, "/")
	if !ok || m.Hash == "" || kind == "Secret" || kind == schemelib.KindProvider || kind == schemelib.KindSessionLog || kind == "ChatSession" {
		return false
	}
	if kind == "DesignDoc" {
		repo, path, ok := strings.Cut(tail, "/")
		if !ok || d.o.chat == nil || d.o.chat.Index == nil {
			return false
		}
		doc, ok := d.o.chat.Index.Get("Doc", contextidx.DesignDocScope(repo), contextidx.DesignDocName(path))
		return ok && visibility(r.Context()).designAccess(doc.System)
	}
	_, scope, name, ok := chatModeObjectRef(m.Ref, kind)
	if !ok || d.objects == nil || !d.sch.ReadAdmitted(kind) || !contextDocVisible(r, contextidx.DocView{Kind: kind, Scope: scope, Name: name}) {
		return false
	}
	obj, err := d.objects.Get(r.Context(), kind, scope, name)
	return err == nil && obj != nil && obj.Kind == kind && obj.Scope == scope && obj.Name == name
}
