// routes_task_templates.go —— 任务契约的远程询问面（concepts/task-template.md 协议三面之二）。
//
// 远程执行机与本地会话走同一套格式：GET /v1/task-templates 列在册契约（对象与内置
// 兜底合并，同名对象为准），GET /v1/task-templates/{name} 取单份契约本体与摘要。
// 只读读面：模板不在这里创建，创建走 /v1/apply 准入。
package apiserver

import (
	"context"
	"net/http"
	"sort"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type taskTemplateEntry struct {
	Name    string                      `json:"name"`
	Scope   string                      `json:"scope"`
	RV      int64                       `json:"rv,omitempty"`
	Builtin bool                        `json:"builtin,omitempty"`
	Digest  string                      `json:"digest"`
	Spec    *schemelib.TaskTemplateSpec `json:"spec"`
}

func (d *deps) taskTemplateList(w http.ResponseWriter, r *http.Request) {
	out := map[string]taskTemplateEntry{}
	for name, spec := range sessionpolicy.DefaultTaskTemplates() {
		out[name] = taskTemplateEntry{Name: name, Scope: "builtin", Builtin: true,
			Digest: sessionpolicy.TaskTemplateDigest(spec), Spec: spec}
	}
	if repo, ok := d.objects.(repository.Repository); ok {
		rows, err := repo.List(r.Context(), schemelib.KindTaskTemplate, "global")
		if err == nil {
			for _, row := range rows {
				if row == nil {
					continue
				}
				if spec := parseTaskTemplateSpec(row.Content); spec != nil {
					out[row.Name] = taskTemplateEntry{Name: row.Name, Scope: row.Scope, RV: row.ResourceVersion,
						Digest: sessionpolicy.TaskTemplateDigest(spec), Spec: spec}
				}
			}
		}
	}
	names := make([]string, 0, len(out))
	for name := range out {
		names = append(names, name)
	}
	sort.Strings(names)
	items := make([]taskTemplateEntry, 0, len(out))
	for _, name := range names {
		items = append(items, out[name])
	}
	writeJSON(w, http.StatusOK, map[string]any{"count": len(items), "items": items})
}

func (d *deps) taskTemplateGet(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validTaskTemplateName(name) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "模板名非法"})
		return
	}
	if repo, ok := d.objects.(repository.Repository); ok {
		row, err := repo.Get(context.Background(), schemelib.KindTaskTemplate, "global", name)
		if err == nil && row != nil {
			if spec := parseTaskTemplateSpec(row.Content); spec != nil {
				writeJSON(w, http.StatusOK, taskTemplateEntry{Name: name, Scope: row.Scope, RV: row.ResourceVersion,
					Digest: sessionpolicy.TaskTemplateDigest(spec), Spec: spec})
				return
			}
		}
	}
	if spec, ok := sessionpolicy.DefaultTaskTemplates()[name]; ok {
		writeJSON(w, http.StatusOK, taskTemplateEntry{Name: name, Scope: "builtin", Builtin: true,
			Digest: sessionpolicy.TaskTemplateDigest(spec), Spec: spec})
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务模板不在册"})
}

func validTaskTemplateName(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

func parseTaskTemplateSpec(content []byte) *schemelib.TaskTemplateSpec {
	var doc struct {
		Spec *schemelib.TaskTemplateSpec `yaml:"spec"`
	}
	if yaml.Unmarshal(content, &doc) != nil || doc.Spec == nil {
		return nil
	}
	return doc.Spec
}

func registerTaskTemplates(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/task-templates", d.taskTemplateList)
	mux.HandleFunc("GET /v1/task-templates/{name}", d.taskTemplateGet)
}
