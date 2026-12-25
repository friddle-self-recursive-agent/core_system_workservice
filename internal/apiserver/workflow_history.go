package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type historyTarget struct {
	Name    string `json:"name"`
	Count   int    `json:"count"`
	LastRun int64  `json:"lastRun"`
}
type historySummary struct {
	historyTarget
	Registered bool `json:"registered"`
	Unfinished int  `json:"unfinished"`
	StartedAt  any  `json:"startedAt,omitempty"`
}
type historyResult struct {
	Name       string `json:"name"`
	Purged     int    `json:"purged"`
	Spawns     int    `json:"spawns"`
	Dispatches int    `json:"dispatches"`
	Error      string `json:"error,omitempty"`
}
type historyPurger interface {
	PurgeWorkflowHistory(string, int64) (runtimestore.HistoryPurge, error)
}

// 清理按存储中的原名执行。目录归类、运行页检索和事件统计都不能代替这个清单。
func (d *deps) workflowHistory(ctx context.Context) (map[string]*historySummary, error) {
	if d.objects == nil || d.runs == nil {
		return nil, errors.New("工作流定义或运行记录不可读")
	}
	rows := map[string]*historySummary{}
	if err := d.visitWorkRuns(ctx, false, func(run workflow.RunRecord) {
		name := run.Workflow
		if name == "" {
			return
		}
		row := rows[name]
		if row == nil {
			row = &historySummary{historyTarget: historyTarget{Name: name}}
			rows[name] = row
		}
		row.Count++
		if !workflow.IsTerminalRunStatus(run.Status) {
			row.Unfinished++
		}
		if run.Run > row.LastRun {
			row.LastRun = run.Run
			row.StartedAt = formatRunStartedAt(run.StartedAt)
		}
	}); err != nil {
		return nil, err
	}
	objects, err := d.objects.List(ctx, schemelib.KindWorkflow, "")
	if err != nil {
		return nil, err
	}
	for _, obj := range objects {
		if row := rows[obj.Name]; row != nil {
			row.Registered = true
		}
	}
	aliases := d.sch.WorkflowAliases()
	for name, row := range rows {
		row.Registered = row.Registered || workflow.IsBuiltin(name) || d.sch.IsUndeletableWorkflow(name) || aliases[name] != "" || isBuiltinWorkflow(d.objects, name)
	}
	return rows, nil
}

func (d *deps) historyWriter(w http.ResponseWriter, r *http.Request) historyPurger {
	if d.applier == nil {
		writeJSON(w, 405, map[string]any{"error": "历史清理是写面（需 cored --allow-apply）"})
		return nil
	}
	sys := d.o.perm
	if sys == nil {
		sys = &permission.System{}
	}
	if err := sys.Check(*subjectFrom(r, nil), "global", "write", permission.ByRole); err != nil {
		writeJSON(w, 403, map[string]any{"error": "历史清理被权限判定拒绝: " + err.Error()})
		return nil
	}
	purge, ok := d.runs.(historyPurger)
	if !ok {
		writeJSON(w, 405, map[string]any{"error": "运行记录不支持历史清理"})
		return nil
	}
	return purge
}

func purgeHistory(p historyPurger, name string, through int64) historyResult {
	out, err := p.PurgeWorkflowHistory(name, through)
	if err != nil {
		if errors.Is(err, runtimestore.ErrHistoryInFlight) || errors.Is(err, runtimestore.ErrHistoryChanged) {
			return historyResult{Name: name, Error: err.Error()}
		}
		log.Printf("workflow history cleanup %q: %v", name, err)
		return historyResult{Name: name, Error: "运行记录清理失败，请刷新后重试"}
	}
	return historyResult{Name: name, Purged: out.Runs, Spawns: out.Spawns, Dispatches: out.Dispatches}
}

func registerWorkflowHistory(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/workflows/runs/cleanup", func(w http.ResponseWriter, r *http.Request) {
		rows, err := d.workflowHistory(r.Context())
		if err != nil {
			writeObjErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"history": rows})
	})
	// 单项清理也允许在册工作流。批量入口只接受确认时列出的无定义历史名。
	mux.HandleFunc("DELETE /v1/workflows/{name}/history", func(w http.ResponseWriter, r *http.Request) {
		p := d.historyWriter(w, r)
		if p == nil {
			return
		}
		name := strings.TrimSpace(r.PathValue("name"))
		if name == "" {
			writeJSON(w, 400, map[string]any{"error": "workflow 名必填"})
			return
		}
		out := purgeHistory(p, name, 0)
		if out.Error != "" {
			writeJSON(w, 409, out)
			return
		}
		writeJSON(w, 200, map[string]any{"workflow": name, "purged": out.Purged, "spawns": out.Spawns, "dispatches": out.Dispatches})
	})
	mux.HandleFunc("POST /v1/workflows/runs/cleanup", func(w http.ResponseWriter, r *http.Request) {
		p := d.historyWriter(w, r)
		if p == nil {
			return
		}
		var input struct {
			Targets []historyTarget `json:"targets"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil || len(input.Targets) == 0 {
			writeJSON(w, 400, map[string]any{"error": "请选择要清理的历史记录"})
			return
		}
		seen := map[string]bool{}
		for _, t := range input.Targets {
			if t.Name == "" || t.Count < 1 || t.LastRun < 1 || seen[t.Name] {
				writeJSON(w, 400, map[string]any{"error": "清理清单无效，请重新核对"})
				return
			}
			seen[t.Name] = true
		}
		rows, err := d.workflowHistory(r.Context())
		if err != nil {
			writeObjErr(w, err)
			return
		}
		results := make([]historyResult, 0, len(input.Targets))
		for _, t := range input.Targets {
			if r.Context().Err() != nil {
				return
			}
			row := rows[t.Name]
			out := historyResult{Name: t.Name}
			switch {
			case row == nil || row.historyTarget != t:
				out.Error = runtimestore.ErrHistoryChanged.Error()
			case row.Registered:
				out.Error = "工作流已在册，已跳过"
			case row.Unfinished > 0:
				out.Error = runtimestore.ErrHistoryInFlight.Error()
			default:
				out = purgeHistory(p, t.Name, t.LastRun)
			}
			results = append(results, out)
		}
		writeJSON(w, 200, map[string]any{"results": results})
	})
}
