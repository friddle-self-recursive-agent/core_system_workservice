package apiserver

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func (d *deps) saveWorkflowDisplay(w http.ResponseWriter, r *http.Request) {
	if d.applier == nil {
		writeJSON(w, 405, map[string]any{"error": "当前为只读模式"})
		return
	}
	store, ok := d.o.runStore.(runtimestore.DisplayStore)
	if !ok || d.objects == nil {
		writeJSON(w, 503, map[string]any{"error": "展示信息存储不可用"})
		return
	}
	var data runtimestore.WorkflowDisplay
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 12<<10)).Decode(&data); err != nil {
		writeJSON(w, 400, map[string]any{"error": "无法读取工作流展示信息"})
		return
	}
	data.Name = r.PathValue("name")
	data.Title = strings.TrimSpace(data.Title)
	data.Description = strings.TrimSpace(data.Description)
	if data.Scope == "" || strings.ContainsAny(data.Name, "/\\") || data.Title == "" || len([]rune(data.Title)) > 80 || len([]rune(data.Description)) > 500 || data.Revision < 0 {
		writeJSON(w, 400, map[string]any{"error": "请输入名称（最多 80 字）和介绍（最多 500 字）"})
		return
	}
	if d.o.perm == nil || d.o.perm.Check(*subjectFrom(r, nil), data.Scope, "write", permission.ByRole) != nil {
		writeJSON(w, 403, map[string]any{"error": "没有修改该工作流的权限"})
		return
	}
	if data.Scope != "global" || !(workflow.IsBuiltin(data.Name) || d.sch.IsUndeletableWorkflow(data.Name)) {
		obj, err := d.objects.Get(r.Context(), schemelib.KindWorkflow, data.Scope, data.Name)
		if err != nil {
			writeObjErr(w, err)
			return
		}
		if obj == nil {
			writeJSON(w, 404, map[string]any{"error": "工作流不在册"})
			return
		}
	}
	if err := store.SaveWorkflowDisplay(data); err != nil {
		if errors.Is(err, runtimestore.ErrDisplayChanged) {
			writeJSON(w, 409, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 500, map[string]any{"error": "无法保存工作流名称和介绍"})
		return
	}
	data.Revision++
	writeJSON(w, 200, data)
}

func applyWorkflowDisplay(item map[string]any, displays map[string]runtimestore.WorkflowDisplay, scope, name string) {
	if display, ok := displays[scope+"/"+name]; ok {
		item["title"] = display.Title
		item["description"] = display.Description
		item["displayRevision"] = display.Revision
	}
}
