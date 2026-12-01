// terminate_face.go —— run 人工终止路由（POST /v1/workflows/runs/terminate）。
// 载荷 {runs:[int64], reason:string}；能力缺席（旧构建代际）=405。事件留痕：
// 每 Applied 行发 NeedsHuman（dedup=run-terminated:<run>——防重放重复）。
package apiserver

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// RunTerminatorFace run 人工终止口面（workflow.RunLog 满足；代际判别用）。
type RunTerminatorFace interface {
	TerminateRuns(now time.Time, runs []int64, reason string) workflow.TerminateReport
}

func registerRunTerminateRoute(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/workflows/runs/terminate", func(w http.ResponseWriter, r *http.Request) {
		if d.publisher == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "run 终止为写面（需 cored --allow-apply 事件发布链）；缺省只读"})
			return
		}
		term, ok := d.runs.(RunTerminatorFace)
		if !ok || term == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "run 投影面不具备人工终止能力（旧构建代际判别器）"})
			return
		}
		var req struct {
			RunIDs []int64 `json:"runs"`
			Reason string  `json:"reason"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "载荷非法（期望 {runs:[int64], reason}）: " + err.Error()})
			return
		}
		if len(req.RunIDs) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "runs 空——终止是点名动作，不做扫面"})
			return
		}
		rep := term.TerminateRuns(time.Now(), req.RunIDs, req.Reason)
		var eventsFailed []string
		for _, dec := range rep.Decisions {
			if !dec.Applied {
				continue
			}
			involved := dec.Involved
			if involved == "" {
				involved = "Workflow/builtin/" + dec.Workflow
			}
			if _, err := d.publisher.Publish(eventpub.Request{
				Type: "NeedsHuman", Involved: involved,
				DedupKey: "run-terminated:" + strconv.FormatInt(dec.Run, 10),
			}, subjectFrom(r, nil)); err != nil {
				eventsFailed = append(eventsFailed, strconv.FormatInt(dec.Run, 10)+": "+err.Error())
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"requested": rep.Requested, "terminated": rep.Terminated,
			"decisions": rep.Decisions, "eventsFailed": eventsFailed,
		})
	})
}
