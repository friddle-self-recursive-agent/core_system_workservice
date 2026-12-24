package apiserver

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"gopkg.in/yaml.v3"
)

// Only project report metadata and safe summary fields. Runtime settings,
// credentials, and the rest of an arbitrary document never enter this index.
type runDocument struct {
	Kind string `yaml:"kind" json:"kind"`
	Meta struct {
		Name     string    `yaml:"name" json:"name"`
		Scope    string    `yaml:"scope" json:"scope"`
		Workshop string    `yaml:"workshopId" json:"workshopId"`
		Workflow string    `yaml:"workflowRef" json:"workflowRef"`
		Run      int64     `yaml:"runId" json:"runId"`
		Node     string    `yaml:"node" json:"node"`
		At       time.Time `yaml:"at" json:"at"`
	} `yaml:"metadata" json:"metadata"`
	Spec struct {
		Outcome string `yaml:"outcome" json:"outcome"`
		Stream  string `yaml:"stream" json:"stream"`
		Service string `yaml:"service" json:"service"`
	} `yaml:"spec" json:"spec"`
}

func (d *deps) runDocuments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "private, no-store")
	if d.objects == nil {
		writeJSON(w, 503, map[string]string{"error": "文档库不可用"})
		return
	}
	items := []runDocument{}
	for _, kind := range []string{"Judge", "Report"} {
		rows, err := d.objects.List(ctx, kind, "")
		if err != nil {
			writeJSON(w, 503, map[string]string{"error": "报告索引暂不可读"})
			return
		}
		for _, row := range rows {
			if row == nil || row.Kind != kind || d.o.perm != nil && !repository.DocumentAllowed(ctx, row.Scope, "read") {
				continue
			}
			var item runDocument
			if yaml.Unmarshal(row.Content, &item) != nil || item.Kind != kind || item.Meta.Name != row.Name || item.Meta.Scope != row.Scope || item.Meta.Run < 1 || item.Meta.Node == "" || item.Meta.At.IsZero() || !strings.HasPrefix(item.Meta.Workflow, "Workflow/"+row.Scope+"/") {
				continue
			}
			item.Spec.Outcome = workflow.RedactSecrets(item.Spec.Outcome)
			items = append(items, item)
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Meta.At.After(items[j].Meta.At) })
	writeJSON(w, 200, map[string]any{"items": items})
}
